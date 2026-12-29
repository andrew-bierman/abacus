import Foundation

public enum TransportEvent: Sendable, Equatable {
    case line(Data)
    /// A line over the size bound was thrown away; the connection can no longer be trusted.
    case oversize
    case exited(status: Int32, signaled: Bool)
}

/// One child process (or a test double) speaking newline-delimited messages. Single use: a restart makes a
/// new transport. Everything here is non-blocking for the caller.
public protocol ServeTransport: Sendable {
    /// Starts the process. The stream carries every line, then exactly one `.exited`, then ends.
    func start() throws -> AsyncStream<TransportEvent>
    /// Queues one message (a newline is appended). Never blocks; a dead pipe shows up as `.exited`.
    func send(_ message: Data)
    /// The consumer calls this once per `.line` / `.oversize` it has processed: reading stops while the
    /// consumer is more than a bounded number of lines behind (backpressure on the child's stdout).
    func eventHandled()
    /// Closes the child's stdin (end of input is a clean shutdown for the server).
    func closeInput()
    /// SIGTERM, then SIGKILL after two seconds.
    func terminate()
    /// The last few KB of stderr, for a diagnostic. Never parsed.
    var stderrTail: String { get }
}

public extension ServeTransport {
    func eventHandled() {}
}

/// `abacus serve --stdio` as a child process: scrubbed environment, `/` as the working directory, stdin and
/// stdout pipes, stderr drained into a bounded tail.
public final class ProcessTransport: ServeTransport, @unchecked Sendable {
    public struct Options: Sendable {
        public var locator: BinaryLocator
        public var baseEnvironment: [String: String]
        public var trackerDir: String?
        public var demo: Bool
        public var maxLineBytes: Int
        /// Lines the reader may be ahead of the consumer.
        public var maxQueuedLines: Int
        public init(locator: BinaryLocator, baseEnvironment: [String: String] = ProcessInfo.processInfo.environment,
                    trackerDir: String? = nil, demo: Bool = false, maxLineBytes: Int = 20 * 1024 * 1024, maxQueuedLines: Int = 256) {
            self.locator = locator
            self.baseEnvironment = baseEnvironment
            self.trackerDir = trackerDir
            self.demo = demo
            self.maxLineBytes = maxLineBytes
            self.maxQueuedLines = maxQueuedLines
        }
    }

    private let options: Options
    #if os(macOS)
    private static let ignoreSIGPIPE: Void = { signal(SIGPIPE, SIG_IGN) }()

    private let process = Process()
    private let inPipe = Pipe(), outPipe = Pipe(), errPipe = Pipe()
    private let writeQueue = DispatchQueue(label: "abacus.serve.stdin")
    private let credits: DispatchSemaphore
    private let lock = NSLock()
    private var tail = Data()
    private var inputClosed = false

    public init(_ options: Options) {
        self.options = options
        credits = DispatchSemaphore(value: options.maxQueuedLines)
    }

    public var stderrTail: String {
        lock.lock(); defer { lock.unlock() }
        return Sanitize.text(String(decoding: tail, as: UTF8.self), multiline: true)
    }

    public func start() throws -> AsyncStream<TransportEvent> {
        _ = Self.ignoreSIGPIPE
        let exe = try options.locator.resolve()
        process.executableURL = exe
        process.arguments = ["serve", "--stdio"] + (options.demo ? ["--demo"] : [])
        process.environment = CLIRunner.scrubbedEnvironment(from: options.baseEnvironment, trackerDir: options.trackerDir)
        process.currentDirectoryURL = URL(fileURLWithPath: "/")
        process.standardInput = inPipe
        process.standardOutput = outPipe
        process.standardError = errPipe
        let (stream, cont) = AsyncStream<TransportEvent>.makeStream(bufferingPolicy: .unbounded)
        do { try process.run() } catch { throw AbacusError.launchFailed(error.localizedDescription) }

        let errFD = errPipe.fileHandleForReading.fileDescriptor
        Thread.detachNewThread { [self] in
            var buf = [UInt8](repeating: 0, count: 4096)
            while true {
                let n = read(errFD, &buf, buf.count)
                if n <= 0 { break }
                lock.lock()
                tail.append(contentsOf: buf[0..<n])
                if tail.count > 4096 { tail = tail.suffix(4096) }
                lock.unlock()
            }
        }

        let outFD = outPipe.fileHandleForReading.fileDescriptor
        Thread.detachNewThread { [self] in
            var framer = LineFramer(maxLine: options.maxLineBytes)
            var buf = [UInt8](repeating: 0, count: 64 * 1024)
            var stop = false
            while !stop {
                let n = read(outFD, &buf, buf.count)
                if n <= 0 { break }
                for f in framer.push(Data(buf[0..<n])) {
                    // Blocks the reader, so the pipe fills and the child waits: backpressure. A dead child frees it.
                    while credits.wait(timeout: .now() + .milliseconds(200)) == .timedOut, process.isRunning {}
                    switch f {
                    case .line(let d): cont.yield(.line(d))
                    case .oversize: cont.yield(.oversize); stop = true
                    }
                }
            }
            if stop { terminate() }
            process.waitUntilExit()
            cont.yield(.exited(status: process.terminationStatus, signaled: process.terminationReason == .uncaughtSignal))
            cont.finish()
        }
        return stream
    }

    public func eventHandled() { credits.signal() }

    public func send(_ message: Data) {
        let data = message + [0x0A]
        let fd = inPipe.fileHandleForWriting.fileDescriptor
        writeQueue.async { [self] in
            lock.lock(); let closed = inputClosed; lock.unlock()
            if closed { return }
            data.withUnsafeBytes { raw in
                var off = 0
                while off < raw.count {
                    let n = write(fd, raw.baseAddress! + off, raw.count - off)
                    if n < 0 { if errno == EINTR || errno == EAGAIN { continue }; return }
                    off += n
                }
            }
        }
    }

    public func closeInput() {
        writeQueue.async { [self] in
            lock.lock(); let was = inputClosed; inputClosed = true; lock.unlock()
            if !was { try? inPipe.fileHandleForWriting.close() }
        }
    }

    public func terminate() {
        guard process.isRunning else { return }
        process.terminate()
        let pid = process.processIdentifier
        DispatchQueue.global().asyncAfter(deadline: .now() + 2) { [process] in
            if process.isRunning { kill(pid, SIGKILL) }
        }
    }
    #else
    public init(_ options: Options) {
        self.options = options
    }

    public var stderrTail: String { "" }

    public func start() throws -> AsyncStream<TransportEvent> {
        throw AbacusError.tool(
            code: .unsupported,
            message: "Subprocess transport is unavailable on this platform.",
            retryable: false
        )
    }

    public func send(_ message: Data) {}
    public func closeInput() {}
    public func terminate() {}
    #endif
}
