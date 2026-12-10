import Foundation

/// Typed errors surfaced by `AbacusTransport` implementations.
public enum TransportError: Error, LocalizedError, Sendable, Equatable {
    case configuration(ConfigurationError)
    case shutDown
    case launchFailed(String)
    case writeFailed(String)
    case eof(exitCode: Int32?, stderr: String)
    case malformedResponse(String)
    case rpcError(JSONRPCError)

    public var errorDescription: String? {
        switch self {
        case .configuration(let error):
            return error.errorDescription
        case .shutDown:
            return "Abacus transport has been shut down."
        case .launchFailed(let message):
            return "Failed to launch abacus process: \(message)"
        case .writeFailed(let message):
            return "Failed to write JSON-RPC request to stdin: \(message)"
        case .eof(let exitCode, let stderr):
            let statusPart = exitCode.map { "exit code \($0)" } ?? "unknown exit status"
            let trimmedStderr = stderr.trimmingCharacters(in: .whitespacesAndNewlines)
            if trimmedStderr.isEmpty {
                return "Abacus stdout reached EOF (\(statusPart))."
            }
            return "Abacus stdout reached EOF (\(statusPart)); stderr: \(trimmedStderr)"
        case .malformedResponse(let detail):
            return "Malformed JSON-RPC response from abacus: \(detail)"
        case .rpcError(let error):
            if let serveData = error.decodeServeErrorData() {
                return "JSON-RPC error \(error.code) (\(serveData.code)): \(serveData.message)"
            }
            return "JSON-RPC error \(error.code): \(error.message)"
        }
    }
}

/// Empty parameter placeholder for parameterless JSON-RPC requests.
public struct EmptyParams: Encodable, Sendable {}

/// Transport abstraction for sending JSON-RPC 2.0 requests to `abacus`.
public protocol AbacusTransport: Sendable {
    func send<Params: Encodable & Sendable, Result: Decodable & Sendable>(
        method: String,
        params: Params?
    ) async throws -> Result

    func shutdown() async
}

public extension AbacusTransport {
    func send<Result: Decodable & Sendable>(method: String) async throws -> Result {
        try await send(method: method, params: Optional<EmptyParams>.none)
    }
}

/// Persistent stdio JSON-RPC 2.0 transport backed by a single `abacus serve --stdio --demo` child process.
public actor ProcessStdioTransport: AbacusTransport {
    private enum StdoutEvent: Sendable {
        case line(Data)
        case eof(exitCode: Int32?, stderr: String)
    }

    private struct ResponseHeader: Decodable {
        let id: JSONRPCID?
        let method: String?
    }

    private final class ProcessSession: @unchecked Sendable {
        let process: Process
        let stdinPipe: Pipe
        let stdoutPipe: Pipe
        let stderrPipe: Pipe
        private let ioQueue = DispatchQueue(label: "com.abacus.process-stdio-transport.io")
        private var stdoutBuffer = Data()
        private var stderrData = Data()
        private var stdinClosed = false
        private let maxStderrBytes = 64 * 1024

        init(
            binaryPath: String,
            arguments: [String],
            onEvent: @escaping @Sendable (StdoutEvent) -> Void
        ) throws {
            let process = Process()
            process.executableURL = URL(fileURLWithPath: binaryPath)
            process.arguments = arguments

            let stdinPipe = Pipe()
            let stdoutPipe = Pipe()
            let stderrPipe = Pipe()
            process.standardInput = stdinPipe
            process.standardOutput = stdoutPipe
            process.standardError = stderrPipe

            self.process = process
            self.stdinPipe = stdinPipe
            self.stdoutPipe = stdoutPipe
            self.stderrPipe = stderrPipe

            stderrPipe.fileHandleForReading.readabilityHandler = { [weak self] handle in
                let chunk = handle.availableData
                guard let self else { return }
                self.ioQueue.async {
                    if chunk.isEmpty {
                        handle.readabilityHandler = nil
                        return
                    }
                    if self.stderrData.count < self.maxStderrBytes {
                        let remaining = self.maxStderrBytes - self.stderrData.count
                        self.stderrData.append(chunk.prefix(remaining))
                    }
                }
            }

            stdoutPipe.fileHandleForReading.readabilityHandler = { [weak self] handle in
                let chunk = handle.availableData
                guard let self else { return }
                self.ioQueue.async {
                    if chunk.isEmpty {
                        handle.readabilityHandler = nil
                        if !self.stdoutBuffer.isEmpty {
                            let trailing = Self.trimTrailingCarriageReturn(self.stdoutBuffer)
                            self.stdoutBuffer.removeAll(keepingCapacity: false)
                            if !trailing.isEmpty {
                                onEvent(.line(trailing))
                            }
                        }
                        let exitCode: Int32? = self.process.isRunning ? nil : self.process.terminationStatus
                        let stderrText = String(data: self.stderrData, encoding: .utf8) ?? ""
                        onEvent(.eof(exitCode: exitCode, stderr: stderrText))
                        return
                    }

                    self.stdoutBuffer.append(chunk)
                    while let newlineIndex = self.stdoutBuffer.firstIndex(of: 0x0A) {
                        let rawLine = self.stdoutBuffer[..<newlineIndex]
                        let line = Self.trimTrailingCarriageReturn(Data(rawLine))
                        self.stdoutBuffer.removeSubrange(...newlineIndex)
                        onEvent(.line(line))
                    }
                }
            }

            do {
                try process.run()
            } catch {
                stdoutPipe.fileHandleForReading.readabilityHandler = nil
                stderrPipe.fileHandleForReading.readabilityHandler = nil
                throw TransportError.launchFailed(error.localizedDescription)
            }
        }

        deinit {
            terminateAndCleanup()
        }

        func writeLine(_ data: Data) throws {
            var payload = data
            payload.append(0x0A)
            try stdinPipe.fileHandleForWriting.write(contentsOf: payload)
        }

        func closeStdin() {
            guard !stdinClosed else { return }
            stdinClosed = true
            try? stdinPipe.fileHandleForWriting.close()
        }

        func currentStderr() -> String {
            ioQueue.sync {
                String(data: stderrData, encoding: .utf8) ?? ""
            }
        }

        func terminateAndCleanup() {
            stdoutPipe.fileHandleForReading.readabilityHandler = nil
            stderrPipe.fileHandleForReading.readabilityHandler = nil
            closeStdin()
            if process.isRunning {
                process.terminate()
            }
        }

        private static func trimTrailingCarriageReturn(_ data: Data) -> Data {
            if data.last == 0x0D {
                return data.dropLast()
            }
            return data
        }
    }

    private let configuration: AbacusConfiguration
    private let arguments: [String]
    private let encoder: JSONEncoder
    private let decoder: JSONDecoder

    private var session: ProcessSession?
    private var readerTask: Task<Void, Never>?
    private var nextRequestID: Int = 1
    private var pendingRequests: [JSONRPCID: CheckedContinuation<Data, Error>] = [:]
    private var isShutDown = false

    public init(
        configuration: AbacusConfiguration = AbacusConfiguration(),
        arguments: [String] = ["serve", "--stdio", "--demo"]
    ) {
        self.configuration = configuration
        self.arguments = arguments

        let encoder = JSONEncoder()
        encoder.outputFormatting = [.withoutEscapingSlashes]
        self.encoder = encoder
        self.decoder = JSONDecoder()
    }

    deinit {
        readerTask?.cancel()
        session?.terminateAndCleanup()
    }

    public func send<Params: Encodable & Sendable, Result: Decodable & Sendable>(
        method: String,
        params: Params?
    ) async throws -> Result {
        guard !isShutDown else {
            throw TransportError.shutDown
        }

        try startIfNeeded()
        guard let session else {
            throw TransportError.shutDown
        }

        let requestID = JSONRPCID.int(nextRequestID)
        nextRequestID += 1

        let request = JSONRPCRequest(id: requestID, method: method, params: params)
        let encodedRequest: Data
        do {
            encodedRequest = try encoder.encode(request)
        } catch {
            throw TransportError.writeFailed(error.localizedDescription)
        }

        let responseData = try await withCheckedThrowingContinuation { (continuation: CheckedContinuation<Data, Error>) in
            pendingRequests[requestID] = continuation
            do {
                try session.writeLine(encodedRequest)
            } catch {
                pendingRequests.removeValue(forKey: requestID)
                let stderr = session.currentStderr()
                let message = stderr.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
                    ? error.localizedDescription
                    : "\(error.localizedDescription) (stderr: \(stderr.trimmingCharacters(in: .whitespacesAndNewlines)))"
                continuation.resume(throwing: TransportError.writeFailed(message))
            }
        }

        let response: JSONRPCResponse<Result>
        do {
            response = try decoder.decode(JSONRPCResponse<Result>.self, from: responseData)
        } catch {
            let rawText = String(data: responseData, encoding: .utf8) ?? "<non-utf8>"
            throw TransportError.malformedResponse("\(error.localizedDescription); payload=\(rawText)")
        }

        if let rpcError = response.error {
            throw TransportError.rpcError(rpcError)
        }

        guard let result = response.result else {
            throw TransportError.malformedResponse("Response for id \(requestID) contained neither result nor error.")
        }

        return result
    }

    public func shutdown() async {
        guard !isShutDown else { return }
        isShutDown = true

        if let session, session.process.isRunning {
            let shutdownID = JSONRPCID.int(nextRequestID)
            nextRequestID += 1
            let request = JSONRPCRequest<EmptyParams>(id: shutdownID, method: "shutdown", params: nil)
            if let encoded = try? encoder.encode(request) {
                try? session.writeLine(encoded)
            }
            session.closeStdin()

            // Give the child process a brief moment to exit cleanly on EOF/shutdown before terminating.
            let deadline = Date().addingTimeInterval(0.3)
            while session.process.isRunning && Date() < deadline {
                try? await Task.sleep(nanoseconds: 20_000_000)
            }
            if session.process.isRunning {
                session.process.terminate()
            }
        }

        session?.terminateAndCleanup()
        session = nil
        readerTask?.cancel()
        readerTask = nil

        failAllPending(with: TransportError.shutDown)
    }

    private func startIfNeeded() throws {
        if session != nil {
            return
        }

        do {
            try configuration.validate()
        } catch {
            throw TransportError.configuration(error)
        }

        let (stream, continuation) = AsyncStream<StdoutEvent>.makeStream()
        let createdSession = try ProcessSession(
            binaryPath: configuration.binaryPath,
            arguments: arguments,
            onEvent: { event in
                continuation.yield(event)
                if case .eof = event {
                    continuation.finish()
                }
            }
        )
        self.session = createdSession

        self.readerTask = Task { [weak self] in
            for await event in stream {
                guard let self else { break }
                await self.handleStdoutEvent(event)
            }
        }
    }

    private func handleStdoutEvent(_ event: StdoutEvent) {
        switch event {
        case .line(let lineData):
            guard let lineString = String(data: lineData, encoding: .utf8) else {
                return
            }
            if lineString.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
                return
            }
            guard let header = try? decoder.decode(ResponseHeader.self, from: lineData),
                  let responseID = header.id else {
                // Ignore notifications (no id) and non-correlatable lines.
                return
            }
            if let continuation = pendingRequests.removeValue(forKey: responseID) {
                continuation.resume(returning: lineData)
            }

        case .eof(let exitCode, let stderr):
            let resolvedExitCode: Int32?
            if let exitCode {
                resolvedExitCode = exitCode
            } else if let process = session?.process, !process.isRunning {
                resolvedExitCode = process.terminationStatus
            } else {
                resolvedExitCode = nil
            }
            failAllPending(with: TransportError.eof(exitCode: resolvedExitCode, stderr: stderr))
            session?.terminateAndCleanup()
            session = nil
        }
    }

    private func failAllPending(with error: Error) {
        let pending = pendingRequests
        pendingRequests.removeAll()
        for (_, continuation) in pending {
            continuation.resume(throwing: error)
        }
    }
}
