import Foundation

/// Everything the client can fail with, already mapped from core's stable codes (never from prose).
public enum AbacusError: Error, Equatable, Sendable {
    /// The tool said no (a stable code from `docs/tool-contract.md`).
    case tool(code: ErrorCode, message: String, retryable: Bool)
    /// The plan outlived its time to live. Nothing was written: plan again.
    case expired(expiresAt: String?)
    /// The server's queue is full. Nothing ran; ask again after `retryAfterMs`.
    case busy(retryAfterMs: Int?)
    /// A write may or may not have happened. Show "result unknown", offer a refresh, never a retry.
    case unknownOutcome(message: String)
    /// No abacus binary in the bundle or at the configured path.
    case binaryNotFound(searched: [String])
    /// The process could not be started.
    case launchFailed(String)
    /// A read ran out of time (killed by the client's deadline).
    case timedOut(seconds: Double)
    /// The process died from a signal (not our deadline).
    case crashed(signal: Int32)
    /// stdout or stderr exceeded the size bound; the process was killed.
    case outputTooLarge(limit: Int)
    /// stdout was not the document we expected.
    case malformedOutput(String)
    /// The tool speaks a newer contract than this app. Plain "update the app" state, never partial data.
    case unsupportedSchema(found: Int)

    public var isUnknownOutcome: Bool {
        switch self {
        case .unknownOutcome: true
        case .tool(let code, _, _): code == .unknownOutcome
        default: false
        }
    }

    /// An answer that could not be read, was too large, or is newer than this app: Diagnostics explains these.
    public var isUnreadable: Bool {
        switch self { case .malformedOutput, .outputTooLarge, .unsupportedSchema: true; default: false }
    }

    /// Short, human, no tool names (wording rule of the plan).
    public var userMessage: String {
        switch self {
        case .tool(let code, let message, _):
            switch code {
            case .notConnected: Sanitize.line(message)
            case .changed: "The task changed since you looked. Nothing was written. Review it again."
            case .alreadyApplied: "This change was already applied."
            case .unknownOutcome: "Result unknown. The change may or may not have happened. Refresh before trying again."
            case .appliedMismatch: "The change was made, but the result is not the one asked for. Refresh to check."
            case .auditFailed: "The change was not made because it could not be recorded."
            case .timeout: "This took too long. Try again."
            default: Sanitize.line(message)
            }
        case .expired: "This change expired before it was applied. Nothing was written. Prepare it again."
        case .busy: "The engine is busy. Try again in a moment."
        case .unknownOutcome:
            "Result unknown. The change may or may not have happened. Refresh before trying again."
        case .binaryNotFound: "The built-in engine was not found. Choose its location in Settings."
        case .crashed: "The engine stopped unexpectedly."
        case .launchFailed(let m): "The engine could not start: \(Sanitize.line(m))"
        case .timedOut: "This took too long. Try again."
        case .outputTooLarge: "The answer was too large for the app. \(Self.tooLargeStep)"
        case .malformedOutput: "The engine's answer could not be read. \(advice().step)"
        case .unsupportedSchema: "This data is newer than the app understands. Update the app."
        }
    }
}

public extension AbacusError {
    static let tooLargeStep = "Open one project instead of all of them, or leave out projects you do not use (abacus config add exclude PATH)."

    /// A calm explanation and the one next step for a failure of the "could not be read" family, with what Diagnostics
    /// shows next to it. `app` and `engine` are the versions of Abacus and of its engine when both are known: an app that
    /// stayed open across an update talks to a newer engine, and then the step is to open it again.
    struct Advice: Equatable, Sendable {
        public var message: String
        public var step: String
        /// The request and the reason, in words that carry no task text: what to paste into a report.
        public var detail: String?
    }

    func advice(app: String? = nil, engine: String? = nil) -> Advice {
        switch self {
        case .malformedOutput(let d):
            var step = "Try again. If it keeps happening, copy the report in Settings > Diagnostics and send it."
            if let a = app, let e = engine, a != e, a != "0", e != "dev" {
                step = "Abacus \(a) is open with engine \(e). Quit Abacus and open it again."
            }
            return Advice(message: "The engine's answer could not be read.", step: step, detail: Sanitize.line(d))
        case .outputTooLarge(let limit):
            return Advice(message: "The answer was too large for the app.", step: Self.tooLargeStep, detail: "limit \(limit / 1024) KiB")
        case .unsupportedSchema(let found):
            return Advice(message: "This data is newer than the app understands.", step: "Update Abacus.", detail: "schema \(found)")
        default:
            return Advice(message: userMessage, step: "Try again.", detail: nil)
        }
    }

    /// `method: why`, from a failed decode: the path of the field and what was wrong, never a value.
    static func unreadable(_ method: String, _ error: Error) -> AbacusError {
        guard let e = error as? DecodingError else { return .malformedOutput("\(method): the answer is not the expected document") }
        func path(_ c: [CodingKey]) -> String {
            let p = c.map { $0.intValue.map { "[\($0)]" } ?? ".\($0.stringValue)" }.joined()
            return (p.hasPrefix(".") ? String(p.dropFirst()) : p).replacingOccurrences(of: "result.", with: "")
        }
        let why: String
        switch e {
        case .keyNotFound(let k, let c): why = "missing \(path(c.codingPath + [k]))"
        case .typeMismatch(_, let c): why = "unexpected type at \(path(c.codingPath))"
        case .valueNotFound(_, let c): why = "empty value at \(path(c.codingPath))"
        case .dataCorrupted(let c): why = "not valid JSON at \(path(c.codingPath))"
        @unknown default: why = "not readable"
        }
        return .malformedOutput("\(method): \(why)")
    }
}

enum ErrorMapping {
    /// If stdout is an error document (`{"schema_version":1,"error":{...}}`), the mapped error.
    static func fromStdout(_ data: Data) -> AbacusError? {
        guard let env = try? Contract.decoder.decode(ErrorEnvelope.self, from: data) else { return nil }
        if env.error.code == .unknownOutcome || env.error.unknownOutcome == true {
            return .unknownOutcome(message: env.error.message)
        }
        return .tool(code: env.error.code, message: env.error.message, retryable: env.error.retryable ?? false)
    }
}
