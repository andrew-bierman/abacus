import Foundation

/// Text from the tool is untrusted. Core already strips control and format characters, but the app does
/// not rely on that: everything shown passes through here first.
public enum Sanitize {
    /// Removes control characters (keeping `\n` and `\t` only when `multiline`), bidi controls, zero-width
    /// and every other Unicode format character, and turns line/paragraph separators into `\n`
    /// (or a space on one line).
    public static func text(_ s: String, multiline: Bool = false) -> String {
        if isCleanASCII(s, multiline: multiline) { return s }
        var out = String.UnicodeScalarView()
        out.reserveCapacity(s.unicodeScalars.count)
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

    /// Fast byte scan for strings composed solely of printable ASCII (plus `\n` and `\t` when
    /// `multiline`), skipping Unicode scalar decoding, ICU category lookups, and heap allocation.
    private static func isCleanASCII(_ s: String, multiline: Bool) -> Bool {
        for byte in s.utf8 {
            if byte >= 0x20 && byte <= 0x7E { continue }
            if multiline && (byte == 0x0A || byte == 0x09) { continue }
            return false
        }
        return true
    }
}
