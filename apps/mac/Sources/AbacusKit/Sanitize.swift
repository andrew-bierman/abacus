import Foundation

/// Text from the tool is untrusted. Core already strips control and format characters, but the app does
/// not rely on that: everything shown passes through here first.
public enum Sanitize {
    /// Removes control characters (keeping `\n` and `\t` only when `multiline`), bidi controls, zero-width
    /// and every other Unicode format character, and turns line/paragraph separators into `\n`
    /// (or a space on one line).
    public static func text(_ s: String, multiline: Bool = false) -> String {
        var out = String.UnicodeScalarView()
        for u in s.unicodeScalars {
            switch u.properties.generalCategory {
            case .control:
                switch u {
                case "\n": out.append(multiline ? "\n" : " ")
                case "\t", "\r": out.append(multiline && u == "\t" ? "\t" : " ")
                default: continue
                }
            case .format, .surrogate, .privateUse, .unassigned:
                continue
            case .lineSeparator, .paragraphSeparator:
                out.append(multiline ? "\n" : " ")
            default:
                out.append(u)
            }
        }
        return String(out)
    }

    /// One line: the common case for table cells and titles.
    public static func line(_ s: String) -> String { text(s) }
}
