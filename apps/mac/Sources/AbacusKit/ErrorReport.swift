import Foundation

/// What "Copy error" puts on the pasteboard: the message a person read, the technical detail line (the request and the
/// field that failed, never a value) and the versions of the app and of its engine. No task text, no paths, no secrets:
/// every part is a line from `Sanitize` and the callers pass only what the screen already shows.
public enum ErrorReport {
    public static func text(message: String, detail: String? = nil, app: String, engine: String?) -> String {
        var lines = [Sanitize.line(message)]
        if let d = detail, !d.isEmpty { lines.append("Detail: " + Sanitize.line(d)) }
        lines.append("Abacus \(Sanitize.line(app)), engine \(engine.map(Sanitize.line) ?? "unknown")")
        return lines.joined(separator: "\n")
    }

    /// The report of an `AbacusError`: its calm message plus the request and reason when it has them.
    public static func text(_ error: AbacusError, app: String, engine: String?) -> String {
        let a = error.advice(app: app, engine: engine)
        return text(message: error.userMessage, detail: a.detail, app: app, engine: engine)
    }
}
