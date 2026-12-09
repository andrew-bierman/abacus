import Foundation
import Testing
@testable import AbacusKit

/// A task id is bare ("ac-12") or qualified ("project:ac-12", as the All workspaces list names a task).
@Suite struct TaskIDTests {
    @Test func splitsAtTheLastColon() {
        #expect(TaskChange.split("ac-12")?.project == nil)
        #expect(TaskChange.split("abacus:ac-12")?.project == "abacus" && TaskChange.split("abacus:ac-12")?.id == "ac-12")
        #expect(TaskChange.split("rex-fleet (Code):x1")?.project == "rex-fleet (Code)")
        #expect(TaskChange.split("a:b:c1")?.project == "a:b" && TaskChange.split("a:b:c1")?.id == "c1")
        #expect(TaskChange.split("docs #2:ac-01")?.project == "docs #2")
    }

    @Test(arguments: ["", ":", ":ac-1", "p:", "p:-rf", "p:a b", "p:a;b", "p:../x", "-x:ac-1", " p:ac-1", "p :ac-1 ", "p\nq:ac-1", "-rf", "ac 1", "ac/1", "$(x)", "p:ac-1\n"])
    func hostileOrMalformedIdsAreRefused(_ s: String) {
        #expect(!TaskChange.validID(s), "\(s.debugDescription)")
    }

    @Test func aQualifiedIdPassesEveryWriteCheck() throws {
        let id = "my project:ac-12"
        for c in [TaskChange.close(id: id, reason: nil), .reopen(id: id, reason: nil), .comment(id: id, text: "x"), .setPriority(id: id, priority: 1), .assign(id: id, name: "ada")] {
            try c.validate()
        }
        #expect(throws: TaskChange.Invalid.id("-x:ac-1")) { try TaskChange.close(id: "-x:ac-1", reason: nil).validate() }
        try TaskChange.bulk(ids: [id, "my project:ac-13"], op: .close, value: nil, clear: false).validate()
    }
}
