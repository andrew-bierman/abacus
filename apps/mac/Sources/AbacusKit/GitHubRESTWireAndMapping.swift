import Foundation

// MARK: - Mapping Helpers & Static GraphQL Queries

extension GitHubRESTClient {
    private struct CompiledRegex: @unchecked Sendable {
        let regex: NSRegularExpression
        init(_ pattern: String, options: NSRegularExpression.Options) {
            self.regex = try! NSRegularExpression(pattern: pattern, options: options)
        }
    }

    private static let depsRegex = CompiledRegex(
        #"\b(?:blocked\s+by|depends\s+on|requires)\s+(?:([A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+))?#([1-9][0-9]*)\b"#,
        options: [.caseInsensitive, .anchorsMatchLines]
    )

    private static let userProjectV2Query = GitHubRESTClient.makeProjectV2Query(ownerKind: "user")
    private static let organizationProjectV2Query = GitHubRESTClient.makeProjectV2Query(ownerKind: "organization")

    static func projectV2Query(ownerKind: String) -> String {
        ownerKind == "organization" ? organizationProjectV2Query : userProjectV2Query
    }

    static func appendOrUpdate(
        _ items: inout [SourceTaskItem],
        idxByID: inout [String: Int],
        item: SourceTaskItem
    ) {
        if let existingIdx = idxByID[item.id] {
            let existingDate = items[existingIdx].updatedAt.flatMap(TaskSourceSnapshot.parseRFC3339) ?? .distantPast
            let newDate = item.updatedAt.flatMap(TaskSourceSnapshot.parseRFC3339) ?? .distantPast
            if newDate > existingDate {
                items[existingIdx] = item
            }
            return
        }
        idxByID[item.id] = items.count
        items.append(item)
    }

    static func mapRESTIssue(_ raw: RESTIssue, qualifyRepo: String?) -> SourceTaskItem {
        let baseID = "#\(raw.number)"
        let id = (qualifyRepo?.isEmpty == false) ? "\(qualifyRepo!)\(baseID)" : baseID
        let labels = normalizeLabels(raw.labels ?? [])

        var assignee: String?
        if let login = raw.assignee?.login, !login.isEmpty {
            assignee = Sanitize.line(login)
        } else if let firstLogin = raw.assignees?.first?.login, !firstLogin.isEmpty {
            assignee = Sanitize.line(firstLogin)
        }

        let explicitType = raw.type?.name.flatMap(normalizeType)
        let issueType = explicitType ?? mapTypeFromLabels(labels)
        let status = mapStatusFromREST(state: raw.state, labels: labels)
        let closeReason = (status == .closed && raw.stateReason?.isEmpty == false)
            ? raw.stateReason.map { Sanitize.line($0) }
            : nil
        let body = Sanitize.text(raw.body ?? "", multiline: true)

        return SourceTaskItem(
            id: id,
            title: Sanitize.line(raw.title),
            body: body,
            status: status,
            projectStatus: nil,
            priority: mapPriorityFromLabels(labels),
            type: issueType,
            assignee: assignee,
            labels: labels,
            createdAt: raw.createdAt,
            updatedAt: raw.updatedAt,
            closedAt: raw.closedAt,
            closeReason: closeReason,
            dependsOn: parseDepsFromBody(body, defaultRepo: qualifyRepo),
            workspace: nil,
            comments: raw.comments ?? 0
        )
    }

    static func mapProjectItem(
        _ item: GQLProjectItem,
        owner: String,
        repoFilter: String?
    ) -> SourceTaskItem? {
        guard let content = item.content else { return nil }

        var statusField: String?
        for fv in item.fieldValues?.nodes ?? [] {
            let fieldName = fv.field?.name?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
            if fieldName.caseInsensitiveCompare("Status") == .orderedSame,
               let val = fv.name?.trimmingCharacters(in: .whitespacesAndNewlines), !val.isEmpty {
                statusField = Sanitize.line(val)
                break
            }
        }

        switch content.typeName {
        case "Issue":
            guard let number = content.number else { return nil }
            let repoName = Sanitize.line(content.repository?.nameWithOwner ?? "")
                .trimmingCharacters(in: .whitespacesAndNewlines)
            if let repoFilter {
                let wantRepo = "\(owner)/\(repoFilter)"
                guard repoName.caseInsensitiveCompare(wantRepo) == .orderedSame else {
                    return nil
                }
            }
            let qualifyRepo: String?
            if let repoFilter, repoName.caseInsensitiveCompare("\(owner)/\(repoFilter)") == .orderedSame {
                qualifyRepo = nil
            } else {
                qualifyRepo = repoName.isEmpty ? nil : repoName
            }

            let labels = normalizeLabels(content.labels?.nodes ?? [])
            let assignee = (content.assignees?.nodes?.first?.login).flatMap { login -> String? in
                let clean = Sanitize.line(login)
                return clean.isEmpty ? nil : clean
            }
            let explicitType = content.issueType?.name.flatMap(normalizeType)
            let issueType = explicitType ?? mapTypeFromLabels(labels)
            let id = qualifyRepo.map { "\($0)#\(number)" } ?? "#\(number)"
            let status = mapProjectStatus(statusField: statusField, issueState: content.state ?? "OPEN", labels: labels)
            let closeReason = (status == .closed && content.stateReason?.isEmpty == false)
                ? content.stateReason.map { Sanitize.line($0) }
                : nil
            let updatedAt = latestTimestamp(content.updatedAt, item.updatedAt)
            let body = Sanitize.text(content.body ?? "", multiline: true)

            return SourceTaskItem(
                id: id,
                title: Sanitize.line(content.title ?? ""),
                body: body,
                status: status,
                projectStatus: statusField,
                priority: mapPriorityFromLabels(labels),
                type: issueType,
                assignee: assignee,
                labels: labels,
                createdAt: content.createdAt,
                updatedAt: updatedAt,
                closedAt: content.closedAt,
                closeReason: closeReason,
                dependsOn: parseDepsFromBody(body, defaultRepo: qualifyRepo),
                workspace: repoName.isEmpty ? nil : repoName,
                comments: content.comments?.totalCount ?? 0
            )

        case "DraftIssue":
            if repoFilter != nil {
                return nil // Drafts are not bound to a specific repository filter.
            }
            let rawID = (content.id?.trimmingCharacters(in: .whitespacesAndNewlines)).flatMap { $0.isEmpty ? nil : $0 }
                ?? (item.id?.trimmingCharacters(in: .whitespacesAndNewlines))
                ?? ""
            let draftID = Sanitize.line(rawID)
            guard !draftID.isEmpty else { return nil }
            let updatedAt = latestTimestamp(content.updatedAt, item.updatedAt)
            return SourceTaskItem(
                id: "draft:\(draftID)",
                title: Sanitize.line(content.title ?? ""),
                body: Sanitize.text(content.body ?? "", multiline: true),
                status: mapProjectStatus(statusField: statusField, issueState: "open", labels: []),
                projectStatus: statusField,
                priority: 2,
                type: "task",
                assignee: nil,
                labels: [],
                createdAt: content.createdAt,
                updatedAt: updatedAt,
                closedAt: nil,
                closeReason: nil,
                dependsOn: [],
                workspace: nil,
                comments: 0
            )

        default:
            // Skip PullRequest and redacted items.
            return nil
        }
    }

    private static func latestTimestamp(_ a: String?, _ b: String?) -> String? {
        switch (a, b) {
        case (nil, nil): return nil
        case (let sa?, nil): return sa
        case (nil, let sb?): return sb
        case (let sa?, let sb?):
            guard let da = TaskSourceSnapshot.parseRFC3339(sa), let db = TaskSourceSnapshot.parseRFC3339(sb) else {
                return sa.isEmpty ? sb : sa
            }
            return db > da ? sb : sa
        }
    }

    static func normalizeLabels(_ raw: [RESTLabel]) -> [String] {
        var seen: Set<String> = []
        var out: [String] = []
        out.reserveCapacity(raw.count)
        for l in raw {
            let name = Sanitize.line(l.name).trimmingCharacters(in: .whitespacesAndNewlines)
            guard !name.isEmpty, seen.insert(name).inserted else { continue }
            out.append(name)
        }
        return out.sorted()
    }

    /// Single-pass status extraction preserving precedence: `closed > blocked > inProgress > deferred > open`.
    static func mapStatusFromREST(state: String, labels: [String]) -> TaskStatus {
        if state.trimmingCharacters(in: .whitespacesAndNewlines).lowercased() == "closed" {
            return .closed
        }
        var sawInProgress = false
        var sawDeferred = false
        for label in labels {
            switch TaskSourceSnapshot.normalizeToken(label) {
            case "blocked", "status:blocked", "needs-human", "needs_human", "needshuman", "waiting":
                return .blocked
            case "in-progress", "in_progress", "inprogress", "status:in-progress", "status:in_progress", "wip", "in-review", "in_review":
                sawInProgress = true
            case "deferred", "status:deferred", "backlog", "icebox", "someday", "on-hold", "on_hold":
                sawDeferred = true
            default:
                continue
            }
        }
        if sawInProgress { return .inProgress }
        if sawDeferred { return .deferred }
        return .open
    }

    static func mapProjectStatus(statusField: String?, issueState: String, labels: [String]) -> TaskStatus {
        if issueState.trimmingCharacters(in: .whitespacesAndNewlines).lowercased() == "closed" {
            return .closed
        }
        if let statusField {
            switch TaskSourceSnapshot.normalizeToken(statusField) {
            case "done", "closed", "completed", "shipped", "merged":
                return .closed
            case "blocked", "needs-human", "needs_human", "needshuman", "stuck", "waiting":
                return .blocked
            case "in-progress", "in_progress", "inprogress", "in-review", "in_review", "active", "doing", "wip":
                return .inProgress
            case "deferred", "backlog", "icebox", "someday", "later", "on-hold", "on_hold":
                return .deferred
            case "todo", "to-do", "to_do", "ready", "open", "triage":
                return .open
            default:
                break
            }
        }
        return mapStatusFromREST(state: issueState, labels: labels)
    }

    static func mapPriorityFromLabels(_ labels: [String]) -> Int {
        var best = 2
        var found = false
        for label in labels {
            let p: Int?
            switch TaskSourceSnapshot.normalizeToken(label) {
            case "p0", "priority:0", "priority:p0", "priority/p0", "priority:critical", "critical", "urgent", "sev0":
                p = 0
            case "p1", "priority:1", "priority:p1", "priority/p1", "priority:high", "high", "sev1":
                p = 1
            case "p2", "priority:2", "priority:p2", "priority/p2", "priority:medium", "medium", "normal", "sev2":
                p = 2
            case "p3", "priority:3", "priority:p3", "priority/p3", "priority:low", "low", "sev3":
                p = 3
            case "p4", "priority:4", "priority:p4", "priority/p4", "trivial", "minor":
                p = 4
            default:
                p = nil
            }
            if let p, (!found || p < best) {
                best = p
                found = true
            }
        }
        return best
    }

    static func mapTypeFromLabels(_ labels: [String]) -> String {
        for label in labels {
            if let t = normalizeType(label) {
                return t
            }
        }
        return "task"
    }

    static func normalizeType(_ raw: String) -> String? {
        switch TaskSourceSnapshot.normalizeToken(raw) {
        case "bug", "defect", "regression", "type:bug":
            "bug"
        case "feature", "enhancement", "type:feature":
            "feature"
        case "epic", "initiative", "type:epic":
            "epic"
        case "chore", "maintenance", "tech-debt", "docs", "documentation", "ci", "type:chore":
            "chore"
        case "task", "type:task":
            "task"
        default:
            nil
        }
    }

    static func parseDepsFromBody(_ body: String, defaultRepo: String?) -> [String] {
        // Sound fast-path: every dependency reference requires `#<digits>`.
        guard body.utf8.contains(0x23) else { return [] }
        let nsBody = body as NSString
        let matches = depsRegex.regex.matches(in: body, range: NSRange(location: 0, length: nsBody.length))
        guard !matches.isEmpty else { return [] }
        var seen: Set<String> = []
        var deps: [String] = []
        deps.reserveCapacity(matches.count)
        for m in matches {
            guard m.numberOfRanges >= 3 else { continue }
            let repoRange = m.range(at: 1)
            let numRange = m.range(at: 2)
            guard numRange.location != NSNotFound else { continue }
            let num = nsBody.substring(with: numRange)
            let ref: String
            if repoRange.location != NSNotFound {
                ref = "\(nsBody.substring(with: repoRange))#\(num)"
            } else if let defaultRepo, !defaultRepo.isEmpty {
                ref = "\(defaultRepo)#\(num)"
            } else {
                ref = "#\(num)"
            }
            if seen.insert(ref).inserted {
                deps.append(ref)
            }
        }
        return deps
    }

    private static func makeProjectV2Query(ownerKind: String) -> String {
        """
        query($owner: String!, $number: Int!, $cursor: String) {
          \(ownerKind)(login: $owner) {
            projectV2(number: $number) {
              title
              field(name: "Status") {
                ... on ProjectV2SingleSelectField {
                  options {
                    id
                    name
                  }
                }
              }
              items(first: 100, after: $cursor) {
                pageInfo {
                  hasNextPage
                  endCursor
                }
                nodes {
                  id
                  isArchived
                  updatedAt
                  fieldValues(first: 20) {
                    nodes {
                      ... on ProjectV2ItemFieldSingleSelectValue {
                        name
                        field {
                          ... on ProjectV2SingleSelectField {
                            name
                          }
                        }
                      }
                    }
                  }
                  content {
                    __typename
                    ... on Issue {
                      number
                      title
                      body
                      state
                      stateReason
                      createdAt
                      updatedAt
                      closedAt
                      comments { totalCount }
                      repository { nameWithOwner }
                      assignees(first: 1) { nodes { login } }
                      labels(first: 20) { nodes { name } }
                      issueType { name }
                    }
                    ... on DraftIssue {
                      id
                      title
                      body
                      createdAt
                      updatedAt
                    }
                  }
                }
              }
            }
          }
        }
        """
    }
}

// MARK: - Wire Models

struct APIErrorBody: Decodable {
    let message: String?
}

struct RESTLabel: Decodable {
    let name: String
}

struct RESTUser: Decodable {
    let login: String
}

struct RESTIssueType: Decodable {
    let name: String?
}

struct RESTPullRequestStub: Decodable {}

struct RESTIssue: Decodable {
    let number: Int
    let title: String
    let body: String?
    let state: String
    let stateReason: String?
    let labels: [RESTLabel]?
    let assignee: RESTUser?
    let assignees: [RESTUser]?
    let type: RESTIssueType?
    let createdAt: String?
    let updatedAt: String?
    let closedAt: String?
    let comments: Int?
    let pullRequest: RESTPullRequestStub?

    enum CodingKeys: String, CodingKey {
        case number, title, body, state, labels, assignee, assignees, type, comments
        case stateReason = "state_reason"
        case createdAt = "created_at"
        case updatedAt = "updated_at"
        case closedAt = "closed_at"
        case pullRequest = "pull_request"
    }
}

struct GQLProjectRequest: Encodable {
    let query: String
    let variables: GQLProjectVariables
}

struct GQLProjectVariables: Encodable {
    let owner: String
    let number: Int
    let cursor: String?

    func encode(to encoder: Encoder) throws {
        var container = encoder.container(keyedBy: CodingKeys.self)
        try container.encode(owner, forKey: .owner)
        try container.encode(number, forKey: .number)
        if let cursor {
            try container.encode(cursor, forKey: .cursor)
        } else {
            try container.encodeNil(forKey: .cursor)
        }
    }

    enum CodingKeys: String, CodingKey {
        case owner, number, cursor
    }
}

struct GQLError: Decodable {
    let type: String?
    let message: String?
}

struct GQLProjectResponse: Decodable {
    let data: GQLProjectData?
    let errors: [GQLError]?
}

struct GQLProjectData: Decodable {
    let user: GQLProjectOwner?
    let organization: GQLProjectOwner?
}

struct GQLProjectOwner: Decodable {
    let projectV2: GQLProjectV2?
}

struct GQLProjectV2: Decodable {
    let title: String?
    let field: GQLStatusFieldConfig?
    let items: GQLProjectItems
}

struct GQLStatusFieldConfig: Decodable {
    let options: [GQLStatusOption]?
}

struct GQLStatusOption: Decodable {
    let id: String?
    let name: String
}

struct GQLProjectItems: Decodable {
    let pageInfo: GQLPageInfo
    let nodes: [GQLProjectItem]
}

struct GQLPageInfo: Decodable {
    let hasNextPage: Bool
    let endCursor: String?
}

struct GQLProjectItem: Decodable {
    let id: String?
    let isArchived: Bool?
    let updatedAt: String?
    let fieldValues: GQLFieldValues?
    let content: GQLItemContent?
}

struct GQLFieldValues: Decodable {
    let nodes: [GQLFieldValueNode]
}

struct GQLFieldValueNode: Decodable {
    let name: String?
    let field: GQLFieldName?
}

struct GQLFieldName: Decodable {
    let name: String?
}

struct GQLItemContent: Decodable {
    let typeName: String?
    let id: String?
    let number: Int?
    let title: String?
    let body: String?
    let state: String?
    let stateReason: String?
    let createdAt: String?
    let updatedAt: String?
    let closedAt: String?
    let comments: GQLCount?
    let repository: GQLRepository?
    let assignees: GQLUsersConnection?
    let labels: GQLLabelsConnection?
    let issueType: RESTIssueType?

    enum CodingKeys: String, CodingKey {
        case typeName = "__typename"
        case id, number, title, body, state, stateReason, createdAt, updatedAt, closedAt
        case comments, repository, assignees, labels, issueType
    }
}

struct GQLCount: Decodable {
    let totalCount: Int
}

struct GQLRepository: Decodable {
    let nameWithOwner: String
}

struct GQLUsersConnection: Decodable {
    let nodes: [RESTUser]?
}

struct GQLLabelsConnection: Decodable {
    let nodes: [RESTLabel]?
}
