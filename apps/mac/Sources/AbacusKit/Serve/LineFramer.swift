import Foundation

/// Splits a byte stream into newline-terminated lines of at most `maxLine` bytes. A longer line is read to
/// its end and thrown away (never buffered past the limit) and reported once as `.oversize`; blank lines
/// are ignored; an unterminated tail is not a line.
public struct LineFramer: Sendable {
    public enum Frame: Equatable, Sendable { case line(Data), oversize }

    public let maxLine: Int
    private var buffer = Data()
    private var discarding = false

    public init(maxLine: Int) { self.maxLine = maxLine }

    public var pendingBytes: Int { buffer.count }

    private static func isBlank(_ bytes: Data.SubSequence) -> Bool {
        bytes.allSatisfy { $0 == 0x20 || $0 == 0x0D || $0 == 0x09 }
    }

    public mutating func push(_ chunk: Data) -> [Frame] {
        var out: [Frame] = []
        var rest = chunk[...]
        while !rest.isEmpty {
            if let nl = rest.firstIndex(of: 0x0A) {
                let head = rest[rest.startIndex..<nl]
                rest = rest[rest.index(after: nl)...]
                if discarding { discarding = false; continue } // the oversize notice was already given
                if buffer.isEmpty {
                    if head.count > maxLine {
                        out.append(.oversize)
                    } else if !Self.isBlank(head) {
                        out.append(.line(Data(head)))
                    }
                } else if buffer.count + head.count > maxLine {
                    buffer.removeAll(keepingCapacity: false)
                    out.append(.oversize)
                } else {
                    buffer.append(contentsOf: head)
                    if !Self.isBlank(buffer[...]) {
                        out.append(.line(buffer))
                        buffer = Data()
                    } else {
                        buffer.removeAll(keepingCapacity: true)
                    }
                }
            } else {
                if !discarding {
                    if buffer.count + rest.count > maxLine {
                        buffer.removeAll(keepingCapacity: false)
                        discarding = true
                        out.append(.oversize)
                    } else {
                        buffer.append(contentsOf: rest)
                    }
                }
                rest = rest[rest.endIndex...]
            }
        }
        return out
    }
}
