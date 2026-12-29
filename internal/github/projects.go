package github

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/andrew-bierman/abacus/internal/core"
)

const projectV2QueryTemplate = `query($owner: String!, $number: Int!, $cursor: String) {
  %s(login: $owner) {
    projectV2(number: $number) {
      title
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
}`

type gqlRequest struct {
	Query     string         `json:"query"`
	Variables map[string]any `json:"variables"`
}

type gqlError struct {
	Type    string `json:"type"`
	Message string `json:"message"`
}

type gqlProjectResponse struct {
	Data   map[string]*gqlProjectOwner `json:"data"`
	Errors []gqlError                  `json:"errors"`
}

type gqlProjectOwner struct {
	ProjectV2 *gqlProjectV2 `json:"projectV2"`
}

type gqlProjectV2 struct {
	Title string          `json:"title"`
	Items gqlProjectItems `json:"items"`
}

type gqlProjectItems struct {
	PageInfo struct {
		HasNextPage bool   `json:"hasNextPage"`
		EndCursor   string `json:"endCursor"`
	} `json:"pageInfo"`
	Nodes []gqlProjectItem `json:"nodes"`
}

type gqlProjectItem struct {
	ID          string `json:"id"`
	IsArchived  bool   `json:"isArchived"`
	UpdatedAt   string `json:"updatedAt"`
	FieldValues struct {
		Nodes []struct {
			Name  string `json:"name"`
			Field struct {
				Name string `json:"name"`
			} `json:"field"`
		} `json:"nodes"`
	} `json:"fieldValues"`
	Content *gqlItemContent `json:"content"`
}

type gqlItemContent struct {
	TypeName    string `json:"__typename"`
	ID          string `json:"id"`
	Number      int    `json:"number"`
	Title       string `json:"title"`
	Body        string `json:"body"`
	State       string `json:"state"`
	StateReason string `json:"stateReason"`
	CreatedAt   string `json:"createdAt"`
	UpdatedAt   string `json:"updatedAt"`
	ClosedAt    string `json:"closedAt"`
	Comments    struct {
		TotalCount int `json:"totalCount"`
	} `json:"comments"`
	Repository struct {
		NameWithOwner string `json:"nameWithOwner"`
	} `json:"repository"`
	Assignees struct {
		Nodes []restUser `json:"nodes"`
	} `json:"assignees"`
	Labels struct {
		Nodes []restLabel `json:"nodes"`
	} `json:"labels"`
	IssueType *restIssueType `json:"issueType"`
}

func (p *Provider) snapshotProject(ctx context.Context) (core.TaskSnapshot, error) {
	ownerKind := p.getOwnerKind()
	projectTitle := ""
	var issues []core.TaskIssue
	var warnings []string

	cursor := ""
	visitedCursors := make(map[string]struct{})
	seenIDs := make(map[string]struct{})

	for page := 1; page <= p.maxPages; page++ {
		proj, resolvedKind, err := p.fetchProjectPage(ctx, ownerKind, cursor)
		if err != nil {
			return core.TaskSnapshot{}, err
		}
		ownerKind = resolvedKind
		if proj == nil {
			return core.TaskSnapshot{}, fmt.Errorf("GitHub project %s/#%d not found", p.owner, p.projectNumber)
		}
		p.setOwnerKind(resolvedKind)
		if projectTitle == "" && proj.Title != "" {
			projectTitle = core.Sanitize(proj.Title)
		}

		for _, item := range proj.Items.Nodes {
			if item.IsArchived || item.Content == nil {
				continue
			}
			if mapped, ok := p.mapProjectItem(item); ok {
				if _, dup := seenIDs[mapped.ID]; dup {
					continue
				}
				seenIDs[mapped.ID] = struct{}{}
				issues = append(issues, mapped)
			}
		}

		if !proj.Items.PageInfo.HasNextPage || proj.Items.PageInfo.EndCursor == "" {
			break
		}
		nextCursor := proj.Items.PageInfo.EndCursor
		if _, seen := visitedCursors[nextCursor]; seen {
			warnings = append(warnings, "stopped pagination: repeated GraphQL cursor")
			break
		}
		if page == p.maxPages {
			warnings = append(warnings, fmt.Sprintf("truncated after %d pages (%d project items loaded)", p.maxPages, len(issues)))
			break
		}
		visitedCursors[nextCursor] = struct{}{}
		cursor = nextCursor
	}

	tracker := p.TrackerName()
	if projectTitle != "" {
		tracker = fmt.Sprintf("%s (%s)", tracker, projectTitle)
	}
	return core.TaskSnapshot{
		Issues:   issues,
		ReadAt:   p.now().UTC(),
		Tracker:  tracker,
		Root:     p.Root(),
		Warnings: warnings,
	}, nil
}

func (p *Provider) getOwnerKind() string {
	p.projMu.Lock()
	defer p.projMu.Unlock()
	if p.resolvedOwnerKind != "" {
		return p.resolvedOwnerKind
	}
	return "user"
}

func (p *Provider) setOwnerKind(kind string) {
	p.projMu.Lock()
	p.resolvedOwnerKind = kind
	p.projMu.Unlock()
}

func (p *Provider) fetchProjectPage(ctx context.Context, ownerKind, cursor string) (*gqlProjectV2, string, error) {
	proj, notFoundOwner, err := p.queryProjectOwner(ctx, ownerKind, cursor)
	if err == nil && proj != nil {
		return proj, ownerKind, nil
	}
	// If the first owner kind did not resolve on page 1, fall back to the alternate kind.
	if cursor == "" && (notFoundOwner || proj == nil) {
		altKind := "organization"
		if ownerKind == "organization" {
			altKind = "user"
		}
		altProj, _, altErr := p.queryProjectOwner(ctx, altKind, cursor)
		if altErr == nil && altProj != nil {
			return altProj, altKind, nil
		}
		if err == nil {
			return altProj, altKind, altErr
		}
	}
	return proj, ownerKind, err
}

func (p *Provider) queryProjectOwner(ctx context.Context, ownerKind, cursor string) (*gqlProjectV2, bool, error) {
	vars := map[string]any{
		"owner":  p.owner,
		"number": p.projectNumber,
	}
	if cursor != "" {
		vars["cursor"] = cursor
	} else {
		vars["cursor"] = nil
	}
	payload, err := json.Marshal(gqlRequest{
		Query:     fmt.Sprintf(projectV2QueryTemplate, ownerKind),
		Variables: vars,
	})
	if err != nil {
		return nil, false, fmt.Errorf("encode GraphQL request: %w", err)
	}

	endpoint := p.baseURL.String() + "/graphql"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return nil, false, fmt.Errorf("build GraphQL request: %w", err)
	}
	p.applyHeaders(req)
	req.Header.Set("Content-Type", "application/json")

	resp, err := p.client.Do(req)
	if err != nil {
		return nil, false, fmt.Errorf("GitHub GraphQL request failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	body, err := readBoundedBody(resp.Body)
	if err != nil {
		return nil, false, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, false, p.httpError(resp.StatusCode, resp.Header, body)
	}

	var out gqlProjectResponse
	if err := json.Unmarshal(body, &out); err != nil {
		return nil, false, fmt.Errorf("decode GitHub GraphQL response: %w", err)
	}
	if len(out.Errors) > 0 {
		notFound := true
		msgs := make([]string, 0, len(out.Errors))
		for _, e := range out.Errors {
			if e.Type != "NOT_FOUND" {
				notFound = false
			}
			if e.Message != "" {
				msgs = append(msgs, core.Sanitize(e.Message))
			}
		}
		if owner := out.Data[ownerKind]; owner != nil && owner.ProjectV2 != nil {
			return owner.ProjectV2, false, nil
		}
		return nil, notFound, fmt.Errorf("GitHub GraphQL error: %s", strings.Join(msgs, "; "))
	}
	owner := out.Data[ownerKind]
	if owner == nil || owner.ProjectV2 == nil {
		return nil, true, nil
	}
	return owner.ProjectV2, false, nil
}

func (p *Provider) mapProjectItem(item gqlProjectItem) (core.TaskIssue, bool) {
	c := item.Content
	if c == nil {
		return core.TaskIssue{}, false
	}

	statusField := ""
	priorityField := ""
	for _, fv := range item.FieldValues.Nodes {
		fieldName := strings.TrimSpace(fv.Field.Name)
		if fv.Name == "" {
			continue
		}
		if statusField == "" && strings.EqualFold(fieldName, "Status") {
			statusField = fv.Name
		} else if priorityField == "" && strings.EqualFold(fieldName, "Priority") {
			priorityField = fv.Name
		}
	}

	switch c.TypeName {
	case "Issue":
		repoName := core.Sanitize(strings.TrimSpace(c.Repository.NameWithOwner))
		if p.repo != "" && !strings.EqualFold(repoName, p.owner+"/"+p.repo) {
			return core.TaskIssue{}, false
		}
		qualify := repoName
		if p.repo != "" && strings.EqualFold(repoName, p.owner+"/"+p.repo) {
			qualify = ""
		}
		labels := normalizeLabels(c.Labels.Nodes)
		assignee := ""
		if len(c.Assignees.Nodes) > 0 && c.Assignees.Nodes[0].Login != "" {
			assignee = core.Sanitize(c.Assignees.Nodes[0].Login)
		}
		issueType := ""
		if c.IssueType != nil && c.IssueType.Name != "" {
			issueType = normalizeType(c.IssueType.Name)
		}
		if issueType == "" {
			issueType = mapTypeFromLabels(labels)
		}
		id := "#" + strconv.Itoa(c.Number)
		if qualify != "" {
			id = qualify + id
		}
		status := mapProjectStatus(statusField, c.State, labels)
		closeReason := ""
		if status == "closed" && c.StateReason != "" {
			closeReason = core.Sanitize(c.StateReason)
		}
		updated := parseGitHubTime(c.UpdatedAt)
		if itemUpd := parseGitHubTime(item.UpdatedAt); itemUpd.After(updated) {
			updated = itemUpd
		}
		return core.TaskIssue{
			ID:           id,
			Title:        core.Sanitize(c.Title),
			Description:  core.SanitizeText(c.Body),
			Status:       status,
			Priority:     mapPriorityFromProjectField(priorityField, labels),
			Type:         issueType,
			Assignee:     assignee,
			Labels:       labels,
			CreatedAt:    parseGitHubTime(c.CreatedAt),
			UpdatedAt:    updated,
			ClosedAt:     parseGitHubTime(c.ClosedAt),
			CloseReason:  closeReason,
			Deps:         parseDepsFromBody(c.Body, qualify),
			Workspace:    repoName,
			CommentCount: c.Comments.TotalCount,
		}, true
	case "DraftIssue":
		if p.repo != "" {
			return core.TaskIssue{}, false // Drafts are not bound to a specific repo filter.
		}
		draftID := core.Sanitize(strings.TrimSpace(c.ID))
		if draftID == "" {
			draftID = core.Sanitize(strings.TrimSpace(item.ID))
		}
		updated := parseGitHubTime(c.UpdatedAt)
		if itemUpd := parseGitHubTime(item.UpdatedAt); itemUpd.After(updated) {
			updated = itemUpd
		}
		return core.TaskIssue{
			ID:          "draft:" + draftID,
			Title:       core.Sanitize(c.Title),
			Description: core.SanitizeText(c.Body),
			Status:      mapProjectStatus(statusField, "open", nil),
			Priority:    mapPriorityFromProjectField(priorityField, nil),
			Type:        "task",
			CreatedAt:   parseGitHubTime(c.CreatedAt),
			UpdatedAt:   updated,
		}, true
	default:
		// Skip PullRequest or redacted content items.
		return core.TaskIssue{}, false
	}
}

func (p *Provider) fingerprintProject(ctx context.Context) (string, error) {
	snap, err := p.snapshotProject(ctx)
	if err != nil {
		return "", fmt.Errorf("%w: %w", core.ErrFingerprintFailed, err)
	}
	sorted := slices.Clone(snap.Issues)
	sort.Slice(sorted, func(i, j int) bool {
		return sorted[i].ID < sorted[j].ID
	})
	h := sha256.New()
	_, _ = h.Write([]byte("project:"))
	_, _ = h.Write([]byte(p.Root()))
	for _, it := range sorted {
		_, _ = h.Write([]byte{0})
		_, _ = h.Write([]byte(it.ID))
		_, _ = h.Write([]byte{1})
		_, _ = h.Write([]byte(it.Status))
		_, _ = h.Write([]byte{1})
		_, _ = h.Write([]byte(strconv.Itoa(it.Priority)))
		_, _ = h.Write([]byte{1})
		_, _ = h.Write([]byte(it.Title))
		_, _ = h.Write([]byte{1})
		_, _ = h.Write([]byte(it.UpdatedAt.UTC().Format(time.RFC3339Nano)))
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func (p *Provider) readProjectTask(ctx context.Context, id string) (core.Task, error) {
	snap, err := p.snapshotProject(ctx)
	if err != nil {
		return core.Task{}, err
	}
	for _, it := range snap.Issues {
		if it.ID == id {
			return taskFromIssue(it), nil
		}
	}
	// If repo-scoped, also accept "42" as shorthand for "#42".
	if !strings.Contains(id, "#") && !strings.HasPrefix(id, "draft:") {
		if n, err := strconv.Atoi(id); err == nil && n > 0 {
			shortID := "#" + strconv.Itoa(n)
			for _, it := range snap.Issues {
				if it.ID == shortID {
					return taskFromIssue(it), nil
				}
			}
		}
	}
	return core.Task{}, fmt.Errorf("%w: %s", errors.New("GitHub project item not found"), id)
}
