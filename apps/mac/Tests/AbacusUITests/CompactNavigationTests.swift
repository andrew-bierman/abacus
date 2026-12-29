import Testing
@testable import AbacusUI

struct CompactNavigationTests {
    @Test func primarySectionsMapToDedicatedTabsAndOthersMapToMore() {
        #expect(CompactTab.primarySections == [.factory, .tasks, .board, .agents])
        #expect(CompactTab.tab(for: .factory) == .factory)
        #expect(CompactTab.tab(for: .tasks) == .tasks)
        #expect(CompactTab.tab(for: .board) == .board)
        #expect(CompactTab.tab(for: .agents) == .agents)

        for section in AppSection.allCases where !CompactTab.primarySections.contains(section) {
            #expect(CompactTab.tab(for: section) == .more)
        }
    }

    @Test func moreSectionsPartitionAllRemainingSectionsAndRespectHides() {
        let grouped = AppSection.work + AppSection.fleet + AppSection.system
        let more = CompactTab.moreSections(from: grouped)

        #expect(Set(CompactTab.primarySections).isDisjoint(with: Set(more)))
        #expect(Set(CompactTab.primarySections).union(Set(more)) == Set(AppSection.allCases))
        #expect(more == [.kanban, .graph, .history, .insights, .search, .leases, .queues, .settings])

        let filtered = CompactTab.moreSections(from: grouped) { $0 == .leases || $0 == .tasks }
        #expect(!filtered.contains(.leases))
        #expect(!filtered.contains(.tasks))
        #expect(filtered.contains(.settings))
    }

    @Test func tabMetadataMatchesBackingSectionOrMore() {
        for tab in CompactTab.allCases {
            #expect(!tab.title.isEmpty)
            #expect(!tab.symbol.isEmpty)
            if let section = tab.section {
                #expect(tab.title == section.title)
                #expect(tab.symbol == section.symbol)
            } else {
                #expect(tab == .more)
                #expect(tab.title == "More")
            }
        }
    }
}
