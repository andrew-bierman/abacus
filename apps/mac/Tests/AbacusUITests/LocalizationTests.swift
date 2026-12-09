@testable import AbacusKit
import Foundation
import Testing
@testable import AbacusUI

/// Localization readiness, checked from the view sources and the String Catalog (`Resources/Localizable.xcstrings`,
/// compiled into the app target, where SwiftUI looks up every literal key). Re-generate the catalog after an
/// intended change with `UPDATE_STRINGS=1 swift test --filter LocalizationTests`.
enum ViewSource {
    static let root = URL(fileURLWithPath: #filePath).deletingLastPathComponent().deletingLastPathComponent().deletingLastPathComponent()
    static var catalogURL: URL { root.appendingPathComponent("Resources/Localizable.xcstrings") }

    static func files() throws -> [(name: String, text: String)] {
        let dir = root.appendingPathComponent("Sources/AbacusUI")
        // Recursive (the design system lives in Design/); previews show sample text, not the app's.
        let names = (FileManager.default.enumerator(atPath: dir.path)?.allObjects as? [String] ?? [])
            .filter { $0.hasSuffix(".swift") && !$0.hasSuffix("Previews.swift") }.sorted()
        return try names.map { ($0, try String(contentsOf: dir.appendingPathComponent($0), encoding: .utf8)) }
    }

    /// The widgets whose first argument is a `LocalizedStringKey` when it is a literal (and a raw String otherwise).
    static let widgets = ["Text", "Button", "Label", "Section", "Toggle", "Picker", "TextField", "LabeledContent", "GroupBox",
                          "Menu", "CommandMenu", "ContentUnavailableView", "ProgressView", "Link", "Stepper",
                          // the design-system components that take a LocalizedStringKey
                          "SectionHeader", "StatusBadge", "Pill", "EmptyState", "LoadingState", "KeyValueRow"]
    static let modifiers = [".help", ".navigationTitle", ".accessibilityLabel", ".accessibilityHint"]

    struct Hit { var file: String; var line: Int; var callee: String; var arg: String }

    /// Index just past the string literal that starts at `i` (a quote), honouring `\( ... )` interpolation.
    static func endOfLiteral(_ c: [Character], _ start: Int) -> Int {
        var i = start + 1, depth = 0
        while i < c.count {
            if depth == 0 {
                if c[i] == "\\", i + 1 < c.count { if c[i + 1] == "(" { depth = 1; i += 2; continue }; i += 2; continue }
                if c[i] == "\"" { return i + 1 }
            } else {
                if c[i] == "(" { depth += 1 } else if c[i] == ")" { depth -= 1 }
                else if c[i] == "\"" { i = endOfLiteral(c, i); continue }
            }
            i += 1
        }
        return c.count
    }

    /// The first argument (up to a top-level comma or the closing parenthesis) and everything inside the call.
    static func firstArgument(_ c: [Character], from open: Int) -> (arg: String, all: String) {
        var i = open + 1, depth = 0, argEnd: Int?
        let begin = i
        while i < c.count {
            switch c[i] {
            case "\"": i = endOfLiteral(c, i); continue
            case "(", "[", "{": depth += 1
            case ")", "]", "}":
                if depth == 0 { return (String(c[begin..<(argEnd ?? i)]).trimmingCharacters(in: .whitespacesAndNewlines), String(c[begin..<i])) }
                depth -= 1
            case ",": if depth == 0, argEnd == nil { argEnd = i }
            default: break
            }
            i += 1
        }
        return (String(c[begin...]).trimmingCharacters(in: .whitespacesAndNewlines), String(c[begin...]))
    }

    static func calls(in text: String, file: String, names: [String], dotted: Bool) -> [(Hit, all: String)] {
        let c = Array(text)
        var out: [(Hit, String)] = []
        var i = 0
        func isIdent(_ ch: Character) -> Bool { ch.isLetter || ch.isNumber || ch == "_" }
        while i < c.count {
            for n in names where i + n.count < c.count && String(c[i..<(i + n.count)]) == n && c[i + n.count] == "(" {
                if !dotted, i > 0, isIdent(c[i - 1]) || c[i - 1] == "." { continue } // `Foo.Text(` or `SomeText(`
                let (arg, all) = firstArgument(c, from: i + n.count)
                let line = c[0..<i].filter { $0 == "\n" }.count + 1
                out.append((Hit(file: file, line: line, callee: n, arg: arg), all))
            }
            i += 1
        }
        return out
    }

    /// `"a \(x) b"` -> `a %@ b`. Nil when the text is not exactly one string literal.
    static func canonicalKey(ofLiteral arg: String) -> String? {
        let c = Array(arg)
        guard c.first == "\"", endOfLiteral(c, 0) == c.count else { return nil }
        var out = "", i = 1
        while i < c.count - 1 {
            if c[i] == "\\", c[i + 1] == "(" {
                var depth = 1; i += 2
                while i < c.count, depth > 0 {
                    if c[i] == "\"" { i = endOfLiteral(c, i); continue }
                    if c[i] == "(" { depth += 1 } else if c[i] == ")" { depth -= 1 }
                    i += 1
                }
                out += "%@"
            } else if c[i] == "\\", i + 1 < c.count { out.append(c[i + 1] == "n" ? "\n" : c[i + 1]); i += 2 }
            else { out.append(c[i]); i += 1 }
        }
        return out
    }

    /// Placeholders are compared by position, not by type: `%lld`, `%d`, `%f` and `%1$@` count as `%@`.
    static func canonical(_ key: String) -> String {
        key.replacingOccurrences(of: #"%(\d+\$)?(lld|ld|d|f|@)"#, with: "%@", options: .regularExpression)
    }

    /// Letters outside `\( ... )`.
    static func words(in literalKey: String) -> Int {
        literalKey.replacingOccurrences(of: "%@", with: " ").split { !$0.isLetter }.filter { $0.count >= 3 }.count
    }

    static func usedKeys() throws -> Set<String> {
        var keys = Set<String>()
        for (name, text) in try files() {
            for (h, _) in calls(in: text, file: name, names: widgets, dotted: false) { if let k = canonicalKey(ofLiteral: h.arg) { keys.insert(k) } }
            for (h, _) in calls(in: text, file: name, names: modifiers, dotted: true) { if let k = canonicalKey(ofLiteral: h.arg) { keys.insert(k) } }
            // `prompt: "..."` of `.searchable`
            for m in text.matches(of: /prompt:\s*"([^"\\]*)"/) { keys.insert(String(m.output.1)) }
            // `detail: "..."` of `EmptyState`
            for (_, all) in calls(in: text, file: name, names: ["EmptyState"], dotted: false) {
                for m in all.matches(of: /detail:\s*"([^"\\]*)"/) { keys.insert(String(m.output.1)) }
            }
        }
        return keys
    }

    struct Catalog: Codable {
        struct Entry: Codable { var extractionState: String?; var localizations: [String: Loc]? }
        /// A plain string, or (`variations.plural`) one string per plural category.
        struct Loc: Codable {
            var stringUnit: Unit?
            var variations: Variations?
            init(stringUnit: Unit) { self.stringUnit = stringUnit }
        }
        struct Variations: Codable { var plural: [String: Variant] }
        struct Variant: Codable { var stringUnit: Unit }
        struct Unit: Codable { var state: String; var value: String }
        var sourceLanguage = "en"
        var strings: [String: Entry]
        var version = "1.0"
    }

    static func loadCatalog() throws -> Catalog { try JSONDecoder().decode(Catalog.self, from: Data(contentsOf: catalogURL)) }
}

@Suite struct LocalizationTests {
    @Test func theCatalogHoldsEveryKeyTheViewsAndTheRunTimeListsUse() throws {
        let want = try ViewSource.usedKeys().union(UIStrings.dynamicKeys.map(ViewSource.canonical))
        if ProcessInfo.processInfo.environment["UPDATE_STRINGS"] == "1" {
            var old = (try? ViewSource.loadCatalog())?.strings ?? [:]
            old = old.filter { want.contains(ViewSource.canonical($0.key)) }
            let known = Set(old.keys.map(ViewSource.canonical))
            for k in want.sorted() where !known.contains(k) {
                old[k] = .init(extractionState: "manual", localizations: ["en": .init(stringUnit: .init(state: "translated", value: k))])
            }
            let e = JSONEncoder(); e.outputFormatting = [.prettyPrinted, .sortedKeys, .withoutEscapingSlashes]
            try FileManager.default.createDirectory(at: ViewSource.catalogURL.deletingLastPathComponent(), withIntermediateDirectories: true)
            try e.encode(ViewSource.Catalog(strings: old)).write(to: ViewSource.catalogURL)
        }
        let have = Set(try ViewSource.loadCatalog().strings.keys.map(ViewSource.canonical))
        #expect(want.subtracting(have).isEmpty, "missing from the catalog: \(want.subtracting(have).sorted())")
        #expect(have.subtracting(want).isEmpty, "stale in the catalog: \(have.subtracting(want).sorted())")
        #expect(try ViewSource.loadCatalog().sourceLanguage == "en")
    }

    /// "1 projects need attention" was shown: a count in a sentence has a singular form in the catalog.
    @Test func countedStringsHaveASingularForm() throws {
        let c = try ViewSource.loadCatalog()
        for k in ["%lld projects need attention", "%lld threads", "%lld replies", "%lld groups", "%lld open blockers", "%lld closed tasks hidden",
                  "%@ column, %lld tasks", "%lld results for %@", "%lld tasks selected", "Expires in %lld minutes"] {
            let p = c.strings[k]?.localizations?["en"]?.variations?.plural
            #expect(p?["one"] != nil && p?["other"] != nil, "\(k) needs one and other forms")
        }
        #expect(c.strings["%lld projects need attention"]?.localizations?["en"]?.variations?.plural["one"]?.stringUnit.value == "%lld project needs attention")
    }

    @Test func everyCatalogEntryHasItsEnglishText() throws {
        for (k, e) in try ViewSource.loadCatalog().strings {
            let loc = e.localizations?["en"]
            if let plural = loc?.variations?.plural { // a counted string: one and other, each holding the count
                #expect(plural["one"] != nil && plural["other"] != nil && plural.values.allSatisfy { $0.stringUnit.value.contains("%lld") && $0.stringUnit.state == "translated" }, "\(k)")
            } else {
                #expect(loc?.stringUnit?.value == k && loc?.stringUnit?.state == "translated", "\(k)")
            }
        }
    }

    @Test func noViewBuildsAWidgetFromARawString() throws {
        var problems: [String] = []
        for (name, text) in try ViewSource.files() {
            for (h, all) in ViewSource.calls(in: text, file: name, names: ViewSource.widgets, dotted: false) {
                let a = h.arg
                if a.hasPrefix("\"") {                                                // a literal: a catalog key, and it must say something
                    if let k = ViewSource.canonicalKey(ofLiteral: a), !k.replacingOccurrences(of: "%@", with: "").contains(where: \.isLetter) {
                        problems.append("\(name):\(h.line) \(h.callee)(\(a)) has no words: use Text(verbatim:) or a number format")
                    }
                    continue
                }
                if a.isEmpty || a.hasPrefix("{") || a.hasPrefix("role:") || a.hasPrefix("value:") || a.hasPrefix("systemImage:") { continue }
                if a.hasPrefix("LocalizedStringKey(") || a.hasPrefix("UIStrings.key(") { continue }
                if all.contains("format:") { continue }                                // Text(number, format:)
                if a.hasPrefix("verbatim:") {
                    // data goes through verbatim; a sentence does not
                    let lit = a.dropFirst("verbatim:".count).trimmingCharacters(in: .whitespaces)
                    if let k = ViewSource.canonicalKey(ofLiteral: lit), ViewSource.words(in: k) > 0 {
                        problems.append("\(name):\(h.line) Text(verbatim:) holds words that belong in the catalog: \(k)")
                    }
                    continue
                }
                // a variable declared as LocalizedStringKey in this file is a key too
                if a.range(of: #"^[A-Za-z_][A-Za-z0-9_]*$"#, options: .regularExpression) != nil,
                   text.range(of: "\(a): LocalizedStringKey", options: .literal) != nil { continue }
                problems.append("\(name):\(h.line) \(h.callee)(\(a)...) is a raw String, not a localized key")
            }
            for (h, _) in ViewSource.calls(in: text, file: name, names: ["Safe"], dotted: false) {
                if let k = ViewSource.canonicalKey(ofLiteral: h.arg), ViewSource.words(in: k) > 0 { problems.append("\(name):\(h.line) Safe(\"\(k)\") is a sentence, not data") }
            }
        }
        #expect(problems.isEmpty, "\(problems.joined(separator: "\n"))")
    }

    @Test func theScannerReadsInterpolationsAndNestedQuotes() {
        #expect(ViewSource.canonicalKey(ofLiteral: #""\(r.matched) of \(r.total ?? "x") tasks""#) == "%@ of %@ tasks")
        #expect(ViewSource.canonicalKey(ofLiteral: #""a" + b"#) == nil)
        #expect(ViewSource.canonical("%lld of %1$@ and %d") == "%@ of %@ and %@")
        let hits = ViewSource.calls(in: #"Text("x \(a(b)) y").font(.title); Button(k.title + "...") { go() }"#, file: "t", names: ["Text", "Button"], dotted: false)
        #expect(hits.map(\.0.arg) == [#""x \(a(b)) y""#, #"k.title + "...""#])
        #expect(ViewSource.words(in: "%@ per minute") == 2 && ViewSource.words(in: "P%@") == 0 && ViewSource.words(in: "%@%") == 0)
    }

    @Test func theViewSourcesAreFound() throws {
        #expect(try ViewSource.files().count >= 10 && ViewSource.usedKeys().count > 60)
    }
}
