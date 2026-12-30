package core

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/andrew-bierman/abacus/internal/query"
)

// Global search is a linear scan over documents built from the typed domain reports abacus
// already reads (Tasks snapshot, Board, Leases, Queues). It never runs a tool: a front-end hands
// each domain's last successful read to NewSearchIndex as a SearchFeed. The grammar is the shared
// internal/query one; SearchDoc is the Doc accessor that maps each domain's own fields onto it.

// Search bounds. The query cap is query.MaxLen (256 characters).
const (
	// DefaultSearchLimit is the number of results kept per domain unless asked otherwise.
	DefaultSearchLimit = 20
	// MaxSearchLimit is the largest per-domain limit a caller may ask for.
	MaxSearchLimit = 200
	// MaxSearchDocs is how many documents of one domain a scan covers.
	MaxSearchDocs = 20000
	// MaxSearchTitle is how many characters of a title, id or label are searched and shown.
	MaxSearchTitle = 500
	// MaxSearchBody is how many characters of a document's body are searched.
	MaxSearchBody = 2000
	// TaskStaleAfter is how long an unfinished task may go untouched before `is:stale` holds.
	TaskStaleAfter = 14 * 24 * time.Hour
)

// Why a domain was searched in part (lower case: front-ends put the domain before it).
const (
	SearchReasonRecentTasks = "only recent changes were searched: the full task list could not be read"
	SearchReasonBoardCapped = "only recent threads and open tasks were searched"
)

// SearchOrder is the order of the groups in a report.
var SearchOrder = []DomainID{DomainTasks, DomainBoard, DomainLeases, DomainQueues, DomainAgents}

// SearchKind is what a document is.
type SearchKind string

const (
	KindTask      SearchKind = "task"
	KindThread    SearchKind = "thread"
	KindMessage   SearchKind = "message"
	KindBoardTask SearchKind = "board_task"
	KindLease     SearchKind = "lease"
	KindRun       SearchKind = "run"
	KindQueued    SearchKind = "queued"
	KindAttention SearchKind = "attention"
	KindHistory   SearchKind = "history"
	KindAgent     SearchKind = "agent"
)

// SearchKind bitmasks for fast, map-free field eligibility checks and feed-level pruning.
const (
	kBitTask uint16 = 1 << iota
	kBitThread
	kBitMessage
	kBitBoardTask
	kBitLease
	kBitRun
	kBitQueued
	kBitAttention
	kBitHistory
	kBitAgent
	kBitAll = kBitTask | kBitThread | kBitMessage | kBitBoardTask | kBitLease | kBitRun | kBitQueued | kBitAttention | kBitHistory | kBitAgent
)

func kindBit(k SearchKind) uint16 {
	switch k {
	case KindTask:
		return kBitTask
	case KindThread:
		return kBitThread
	case KindMessage:
		return kBitMessage
	case KindBoardTask:
		return kBitBoardTask
	case KindLease:
		return kBitLease
	case KindRun:
		return kBitRun
	case KindQueued:
		return kBitQueued
	case KindAttention:
		return kBitAttention
	case KindHistory:
		return kBitHistory
	case KindAgent:
		return kBitAgent
	default:
		return 0
	}
}

// fieldKindMask returns the bitmask of SearchKinds that expose canonical grammar field name.
// A predicate on a field a kind lacks excludes that kind.
func fieldKindMask(name string) uint16 {
	switch name {
	case "in", "id", "title":
		return kBitAll
	case "status":
		return kBitTask | kBitBoardTask | kBitLease | kBitRun | kBitQueued | kBitHistory | kBitAgent
	case "who":
		return kBitTask | kBitThread | kBitMessage | kBitBoardTask | kBitLease | kBitRun | kBitAgent
	case "label", "type", "priority", "parent", "has", "blocked", "ready", "created":
		return kBitTask
	case "channel":
		return kBitThread | kBitMessage | kBitBoardTask
	case "phase", "workflow":
		return kBitRun
	case "is":
		return kBitTask | kBitLease | kBitRun
	case "updated":
		return kBitTask | kBitThread | kBitMessage | kBitHistory | kBitAgent
	case "expires":
		return kBitLease
	default:
		return 0
	}
}

const (
	prepRefLower uint8 = 1 << iota
	prepTitleLower
	prepBodyLower
	prepLabelsLower
	prepReady
)

var searchIsValues = func() [8][]string {
	names := [3]string{"blocked", "ready", "stale"}
	var out [8][]string
	for mask := 1; mask < 8; mask++ {
		var s []string
		for bit, name := range names {
			if mask&(1<<bit) != 0 {
				s = append(s, name)
			}
		}
		out[mask] = s
	}
	return out
}()

// SearchDoc is one searchable item. ID is what the owning section selects on a jump (Target, when
// set, is the row that shows it: a reply is shown by its thread). Ref is the id as the domain
// names it.
type SearchDoc struct {
	Domain DomainID
	Kind   SearchKind
	ID     string
	Target string
	Ref    string
	Title  string
	Body   string
	Meta   string // the short secondary text of a result row

	Status, Who, Type, Parent, Channel, Phase, Workflow string
	Labels                                              []string
	Priority                                            int
	HasPriority                                         bool
	Blocked, Ready, HasDerived                          bool
	Stale                                               bool
	Has                                                 []string
	Updated, Created, Expires                           time.Time

	// Prepared searchable text fields (cut to MaxSearchTitle / MaxSearchBody). Non-ASCII
	// strings are pre-lowercased once; pure ASCII strings stay zero-alloc and fold on the fly.
	refText    string
	titleText  string
	bodyText   string
	labelTexts []string // nil when every label fits MaxSearchTitle and is pure ASCII
	prepFlags  uint8
}

// cutRunes is s cut to at most n characters (a string no longer than n bytes needs no counting).
func cutRunes(s string, n int) string {
	if len(s) <= n {
		return s
	}
	count := 0
	for i := range s { // stops at the n-th character: a huge string is never converted whole
		if count == n {
			return s[:i]
		}
		count++
	}
	return s
}

// prepText cuts s to maxRunes and reports whether the returned string is already lower-cased.
// Pure ASCII strings never allocate; non-ASCII strings are lower-cased once during prepare.
func prepText(s string, maxRunes int) (string, bool) {
	s = cutRunes(s, maxRunes)
	hasUpper := false
	for i := 0; i < len(s); i++ {
		b := s[i]
		if b >= utf8.RuneSelf {
			return strings.ToLower(s), true
		}
		if b >= 'A' && b <= 'Z' {
			hasUpper = true
		}
	}
	return s, !hasUpper
}

// prepare cuts the free-text fields once and pre-lowercases any non-ASCII text so scans do not
// allocate per document or word. Every field is cut first: a multi-megabyte one-line message is
// never lower-cased or scanned whole.
func (d *SearchDoc) prepare() {
	var flags uint8 = prepReady
	var lower bool
	d.refText, lower = prepText(d.Ref, MaxSearchTitle)
	if lower {
		flags |= prepRefLower
	}
	d.titleText, lower = prepText(d.Title, MaxSearchTitle)
	if lower {
		flags |= prepTitleLower
	}
	d.bodyText, lower = prepText(d.Body, MaxSearchBody)
	if lower {
		flags |= prepBodyLower
	}
	labelsLower := true
	var customLabels []string
	for i, l := range d.Labels {
		lt, lLower := prepText(l, MaxSearchTitle)
		if !lLower {
			labelsLower = false
		}
		if lt != l && customLabels == nil {
			customLabels = make([]string, len(d.Labels))
			copy(customLabels, d.Labels[:i])
		}
		if customLabels != nil {
			customLabels[i] = lt
		}
	}
	d.labelTexts = customLabels
	if labelsLower {
		flags |= prepLabelsLower
	}
	d.prepFlags = flags
}

func (d *SearchDoc) labelAt(i int) string {
	if d.labelTexts != nil {
		return d.labelTexts[i]
	}
	return d.Labels[i]
}

// TextCount and TextAt implement query.TextFields so query.Matcher scans id, title, labels, and
// body without allocating a []string per document.
func (d *SearchDoc) TextCount() int {
	if d.prepFlags&prepReady == 0 {
		return 0
	}
	return 3 + len(d.Labels)
}

func (d *SearchDoc) TextAt(i int) string {
	switch i {
	case 0:
		return d.refText
	case 1:
		return d.titleText
	}
	if n := len(d.Labels); i < 2+n {
		return d.labelAt(i - 2)
	}
	return d.bodyText
}

// Text is what free words search: id, title, labels and body.
func (d *SearchDoc) Text() []string {
	if d.prepFlags&prepReady == 0 {
		return nil
	}
	out := make([]string, 0, 3+len(d.Labels))
	out = append(out, d.refText, d.titleText)
	for i := range d.Labels {
		out = append(out, d.labelAt(i))
	}
	return append(out, d.bodyText)
}

func strs(s string) query.Value {
	if s == "" {
		return query.Value{}
	}
	return query.Value{Str: s}
}

func tval(t time.Time) query.Value { return query.Value{Time: t, HasTime: !t.IsZero()} }

// Field maps the grammar's canonical fields onto the document.
func (d *SearchDoc) Field(name string) (query.Value, bool) {
	if kindBit(d.Kind)&fieldKindMask(name) == 0 {
		return query.Value{}, false
	}
	switch name {
	case "in":
		return query.Value{Str: string(d.Domain)}, true
	case "id":
		return strs(d.Ref), true
	case "title":
		if d.Kind == KindRun {
			return query.Value{Strs: []string{d.Ref, d.Title}}, true
		}
		return strs(d.Title), true
	case "status":
		return strs(d.Status), true
	case "who":
		return strs(d.Who), true
	case "label":
		return query.Value{Strs: d.Labels}, true
	case "type":
		return strs(d.Type), true
	case "parent":
		return strs(d.Parent), true
	case "channel":
		return strs(d.Channel), true
	case "phase":
		return strs(d.Phase), true
	case "workflow":
		return strs(d.Workflow), true
	case "priority":
		return query.Value{Num: d.Priority, HasNum: d.HasPriority}, true
	case "blocked":
		return query.Value{Bool: d.Blocked, HasBool: d.HasDerived}, true
	case "ready":
		return query.Value{Bool: d.Ready, HasBool: d.HasDerived}, true
	case "is":
		mask := 0
		if d.Blocked && d.HasDerived {
			mask |= 1
		}
		if d.Ready && d.HasDerived {
			mask |= 2
		}
		if d.Stale {
			mask |= 4
		}
		return query.Value{Strs: searchIsValues[mask]}, true
	case "has":
		return query.Value{Strs: d.Has}, true
	case "updated":
		return tval(d.Updated), true
	case "created":
		return tval(d.Created), true
	case "expires":
		return tval(d.Expires), true
	}
	return query.Value{}, false
}

// SearchState is whether a domain could be searched.
type SearchState string

const (
	SearchSearched     SearchState = "searched"
	SearchLoading      SearchState = "loading"
	SearchNotConnected SearchState = "not_connected"
	SearchDegraded     SearchState = "degraded"
)

// SearchFeed is one domain's last successful read, as documents, with how fresh it is. A feed
// that could not be read carries State and Reason instead of documents.
type SearchFeed struct {
	Domain    DomainID
	State     SearchState // empty means searched
	Reason    string
	ReadAt    time.Time
	PollEvery time.Duration // how often the domain is re-read; 0 means a fresh read, never stale
	Docs      []SearchDoc
}

// SearchOptions bound one search.
type SearchOptions struct {
	Now     time.Time
	Limit   int        // per domain; 0 means DefaultSearchLimit
	Domains []DomainID // nil means every domain
}

// SearchResult is one hit.
type SearchResult struct {
	Domain  DomainID   `json:"domain"`
	Kind    SearchKind `json:"kind"`
	ID      string     `json:"id"`
	Target  string     `json:"target,omitempty"`
	Label   string     `json:"label"`
	Title   string     `json:"title"`
	Meta    string     `json:"meta,omitempty"`
	Status  string     `json:"status,omitempty"`
	Snippet string     `json:"snippet,omitempty"`
	Matched []string   `json:"matched,omitempty"`
	Rank    int        `json:"rank"`
	Stale   bool       `json:"stale,omitempty"`
	Age     string     `json:"age,omitempty"`
}

// Jump is the row id a section selects for this result.
func (r SearchResult) Jump() string {
	if r.Target != "" {
		return r.Target
	}
	return r.ID
}

// SearchGroup is one domain's hits: Total is every match, Results the first Limit of them.
type SearchGroup struct {
	Domain    DomainID       `json:"domain"`
	Title     string         `json:"title"`
	Total     int            `json:"total"`
	Truncated int            `json:"truncated,omitempty"`
	Results   []SearchResult `json:"results"`
}

// SearchDomain says what happened to one domain: searched, loading, not connected or degraded.
type SearchDomain struct {
	Domain DomainID    `json:"domain"`
	Title  string      `json:"title"`
	State  SearchState `json:"state"`
	Reason string      `json:"reason,omitempty"`
	Docs   int         `json:"docs"`
	ReadAt string      `json:"read_at,omitempty"`
	Age    string      `json:"age,omitempty"`
	Stale  bool        `json:"stale,omitempty"`
}

// Searched reports that the domain's documents were scanned: read normally, or read from a
// reduced source (degraded with something to search).
func (d SearchDomain) Searched() bool {
	return d.State == SearchSearched || (d.State == SearchDegraded && d.Docs > 0)
}

// Reduced reports a domain that was searched but only in part; Reason says how.
func (d SearchDomain) Reduced() bool { return d.Searched() && d.Reason != "" }

// SearchReport is the result of one search: groups with hits, in SearchOrder, and a status per
// domain, so a domain that was not searched is named rather than silently absent.
type SearchReport struct {
	SchemaVersion int            `json:"schema_version"`
	Query         string         `json:"query"`
	Total         int            `json:"total"`
	Groups        []SearchGroup  `json:"groups"`
	Domains       []SearchDomain `json:"domains"`
}

type preparedFeed struct {
	feed      SearchFeed
	kindMask  uint16
	singleDom bool // true when every doc in feed has doc.Domain == feed.Domain
}

// SearchIndex is the documents of every domain, ready to scan.
type SearchIndex struct{ feeds map[DomainID]preparedFeed }

// NewSearchIndex indexes the feeds (a later feed of the same domain replaces an earlier one).
func NewSearchIndex(feeds ...SearchFeed) *SearchIndex {
	ix := &SearchIndex{feeds: make(map[DomainID]preparedFeed, len(feeds))}
	for _, f := range feeds {
		ix.Replace(f)
	}
	return ix
}

// Replace swaps one domain's feed, preparing only that feed: a front-end whose one domain was
// just re-read does not re-prepare the others.
func (ix *SearchIndex) Replace(f SearchFeed) {
	docs := f.Docs
	if len(docs) > MaxSearchDocs {
		docs = docs[:MaxSearchDocs]
		f.Reason = JoinSearchReasons(f.Reason, fmt.Sprintf("only the first %d were searched", MaxSearchDocs))
	}
	f.Docs = make([]SearchDoc, len(docs))
	copy(f.Docs, docs)
	var kindMask uint16
	singleDom := true
	for i := range f.Docs {
		d := &f.Docs[i]
		d.prepare()
		kindMask |= kindBit(d.Kind)
		if d.Domain != f.Domain {
			singleDom = false
		}
	}
	ix.feeds[f.Domain] = preparedFeed{feed: f, kindMask: kindMask, singleDom: singleDom}
}

// JoinSearchReasons joins two reasons for one domain.
func JoinSearchReasons(a, b string) string {
	if a == "" {
		return b
	}
	return a + "; " + b
}

// SearchStale is the staleness rule: a read older than twice its poll interval. A feed with no
// read time or no interval is a fresh read and is never stale.
func SearchStale(readAt, now time.Time, poll time.Duration) bool {
	return !readAt.IsZero() && poll > 0 && now.Sub(readAt) > 2*poll
}

// SearchAge is a short age: "just now", "3m", "2h", "5d".
func SearchAge(d time.Duration) string {
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d/time.Minute))
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh", int(d/time.Hour))
	}
	return fmt.Sprintf("%dd", int(d/(24*time.Hour)))
}

type domainProbe DomainID

func (d domainProbe) Field(name string) (query.Value, bool) {
	if name == "in" {
		return query.Value{Str: string(d)}, true
	}
	return query.Value{}, false
}

func (domainProbe) Text() []string { return nil }

// Search runs text against the index. A query that does not parse returns the typed
// *query.Error (with its column). An empty query matches nothing.
func (ix *SearchIndex) Search(text string, o SearchOptions) (SearchReport, error) {
	rep := SearchReport{SchemaVersion: SchemaVersion, Groups: []SearchGroup{}, Domains: make([]SearchDomain, 0, len(SearchOrder))}
	q, err := query.Parse(text)
	if err != nil {
		return rep, err
	}
	rep.Query = q.String()
	limit := o.Limit
	if limit <= 0 {
		limit = DefaultSearchLimit
	}
	limit = min(limit, MaxSearchLimit)

	var (
		matcher      query.Matcher
		rankWords    []compiledRankWord
		allPredKinds uint16 = kBitAll
		inMatcher    query.Matcher
		hasInPred    bool
	)
	if !q.Empty() {
		matcher = q.Compile(o.Now)
		rankWords = compileRankWords(q.Words)
		var inPreds []query.Pred
		for _, p := range q.Preds {
			allPredKinds &= fieldKindMask(p.Field)
			if p.Field == "in" {
				inPreds = append(inPreds, p)
			}
		}
		if len(inPreds) > 0 {
			hasInPred = true
			inMatcher = (query.Query{Preds: inPreds}).Compile(o.Now)
		}
	}

	wanted := func(d DomainID) bool { return len(o.Domains) == 0 || slices.Contains(o.Domains, d) }
	for _, d := range SearchOrder {
		if !wanted(d) {
			continue
		}
		pf, ok := ix.feeds[d]
		f := pf.feed
		st := SearchDomain{Domain: d, Title: d.Title(), State: f.State, Reason: Sanitize(f.Reason), Docs: len(f.Docs)}
		if !ok {
			st.State = SearchLoading
		}
		if st.State == "" {
			st.State = SearchSearched
		}
		if !f.ReadAt.IsZero() {
			st.ReadAt = f.ReadAt.UTC().Format(time.RFC3339)
			st.Age = SearchAge(o.Now.Sub(f.ReadAt))
			st.Stale = SearchStale(f.ReadAt, o.Now, f.PollEvery)
		}
		rep.Domains = append(rep.Domains, st)
		if q.Empty() || len(f.Docs) == 0 {
			continue
		}
		if len(q.Preds) > 0 && pf.kindMask&allPredKinds == 0 {
			continue
		}
		if hasInPred && pf.singleDom && !inMatcher.Match(domainProbe(d)) {
			continue
		}
		g := scan(matcher, q, rankWords, f, st, limit)
		if g.Total > 0 {
			rep.Total += g.Total
			rep.Groups = append(rep.Groups, g)
		}
	}
	return rep, nil
}

type hit struct {
	doc  *SearchDoc
	rank int
	idx  int
}

func compareHitTie(a *SearchDoc, aIdx int, b *SearchDoc, bIdx int) int {
	if c := cmp.Compare(boolInt(a.Updated.IsZero()), boolInt(b.Updated.IsZero())); c != 0 { // undated last
		return c
	}
	if c := b.Updated.Compare(a.Updated); c != 0 { // newest first
		return c
	}
	if c := strings.Compare(a.ID, b.ID); c != 0 {
		return c
	}
	if c := strings.Compare(string(a.Kind), string(b.Kind)); c != 0 {
		return c
	}
	return cmp.Compare(aIdx, bIdx)
}

func compareHit(a, b hit) int {
	if c := cmp.Compare(a.rank, b.rank); c != 0 {
		return c
	}
	return compareHitTie(a.doc, a.idx, b.doc, b.idx)
}

func hitHeapSiftUp(h []hit, i int) {
	for i > 0 {
		p := (i - 1) / 2
		if compareHit(h[i], h[p]) <= 0 {
			break
		}
		h[i], h[p] = h[p], h[i]
		i = p
	}
}

func hitHeapSiftDown(h []hit, i int) {
	n := len(h)
	for {
		l := 2*i + 1
		if l >= n {
			break
		}
		best := l
		if r := l + 1; r < n && compareHit(h[r], h[l]) > 0 {
			best = r
		}
		if compareHit(h[best], h[i]) <= 0 {
			break
		}
		h[i], h[best] = h[best], h[i]
		i = best
	}
}

func scan(m query.Matcher, q query.Query, rankWords []compiledRankWord, f SearchFeed, st SearchDomain, limit int) SearchGroup {
	capTop := min(len(f.Docs), limit)
	top := make([]hit, 0, capTop)
	total := 0
	for i := range f.Docs {
		d := &f.Docs[i]
		if !m.Match(d) {
			continue
		}
		total++
		if limit <= 0 {
			continue
		}
		if len(top) < limit {
			h := hit{doc: d, rank: rankOfBound(rankWords, d, tierOther), idx: i}
			top = append(top, h)
			hitHeapSiftUp(top, len(top)-1)
			continue
		}
		worst := top[0]
		maxRank := worst.rank
		if compareHitTie(d, i, worst.doc, worst.idx) >= 0 {
			maxRank--
		}
		if len(rankWords) == 0 {
			if tierNone <= maxRank {
				top[0] = hit{doc: d, rank: tierNone, idx: i}
				hitHeapSiftDown(top, 0)
			}
			continue
		}
		if maxRank < 0 {
			continue
		}
		if rank := rankOfBound(rankWords, d, maxRank); rank <= maxRank {
			top[0] = hit{doc: d, rank: rank, idx: i}
			hitHeapSiftDown(top, 0)
		}
	}
	slices.SortFunc(top, compareHit)
	g := SearchGroup{Domain: f.Domain, Title: f.Domain.Title(), Total: total, Results: make([]SearchResult, 0, len(top))}
	for _, h := range top {
		g.Results = append(g.Results, resultOf(q, rankWords, h, st))
	}
	g.Truncated = total - len(g.Results)
	return g
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// Ranking tiers, best first: an exact id, an id prefix, a whole word of the title, a part of the
// title, a label, the body. A document is as good as its weakest word.
const (
	tierID = iota
	tierIDPrefix
	tierTitleWord
	tierTitle
	tierLabel
	tierBody
	tierOther
	tierNone // no free words: ordered by recency alone
)

type compiledRankWord struct {
	text       string
	lowerASCII bool
	wordOnly   bool
}

func compileRankWords(words []query.Word) []compiledRankWord {
	if len(words) == 0 {
		return nil
	}
	out := make([]compiledRankWord, len(words))
	for i, w := range words {
		lowerASCII := true
		for j := 0; j < len(w.Text); j++ {
			b := w.Text[j]
			if b >= utf8.RuneSelf || (b >= 'A' && b <= 'Z') {
				lowerASCII = false
				break
			}
		}
		wordOnly := w.Text != ""
		if lowerASCII {
			for j := 0; j < len(w.Text); j++ {
				if !isASCIIWordByte(w.Text[j]) {
					wordOnly = false
					break
				}
			}
		} else {
			for _, r := range w.Text {
				if !isWordRune(r) {
					wordOnly = false
					break
				}
			}
		}
		out[i] = compiledRankWord{text: w.Text, lowerASCII: lowerASCII, wordOnly: wordOnly}
	}
	return out
}

func toLowerASCII(b byte) byte {
	if b >= 'A' && b <= 'Z' {
		return b + ('a' - 'A')
	}
	return b
}

func isASCIIWordByte(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9')
}

func equalFoldStr(s string, sLower bool, w compiledRankWord) bool {
	if sLower {
		return s == w.text
	}
	if !w.lowerASCII || len(s) != len(w.text) {
		return false
	}
	for i := 0; i < len(s); i++ {
		if toLowerASCII(s[i]) != w.text[i] {
			return false
		}
	}
	return true
}

func hasPrefixFoldStr(s string, sLower bool, w compiledRankWord) bool {
	if sLower {
		return strings.HasPrefix(s, w.text)
	}
	if !w.lowerASCII || len(s) < len(w.text) {
		return false
	}
	for i := 0; i < len(w.text); i++ {
		if toLowerASCII(s[i]) != w.text[i] {
			return false
		}
	}
	return true
}

func indexFoldASCII(hay, needle string) int {
	nLen := len(needle)
	if nLen == 0 {
		return 0
	}
	if nLen > len(hay) {
		return -1
	}
	c0 := needle[0]
	c0Upper := c0
	if c0 >= 'a' && c0 <= 'z' {
		c0Upper = c0 - ('a' - 'A')
	}
	last := len(hay) - nLen
	for i := 0; i <= last; i++ {
		b := hay[i]
		if b != c0 && b != c0Upper {
			continue
		}
		j := 1
		for ; j < nLen; j++ {
			if toLowerASCII(hay[i+j]) != needle[j] {
				break
			}
		}
		if j == nLen {
			return i
		}
	}
	return -1
}

func containsFoldStr(s string, sLower bool, w compiledRankWord) bool {
	if sLower {
		return strings.Contains(s, w.text)
	}
	if !w.lowerASCII {
		return false
	}
	return indexFoldASCII(s, w.text) >= 0
}

func wordTierBound(w compiledRankWord, d *SearchDoc, maxRank int) int {
	refLower := d.prepFlags&prepRefLower != 0
	if equalFoldStr(d.refText, refLower, w) {
		return tierID
	}
	if maxRank <= tierID {
		return tierOther
	}
	if hasPrefixFoldStr(d.refText, refLower, w) {
		return tierIDPrefix
	}
	if maxRank <= tierIDPrefix {
		return tierOther
	}
	titleLower := d.prepFlags&prepTitleLower != 0
	if containsFoldStr(d.titleText, titleLower, w) {
		if hasWholeWordFold(d.titleText, titleLower, w) {
			return tierTitleWord
		}
		return tierTitle
	}
	if maxRank <= tierTitle {
		return tierOther
	}
	labelsLower := d.prepFlags&prepLabelsLower != 0
	for i := range d.Labels {
		if containsFoldStr(d.labelAt(i), labelsLower, w) {
			return tierLabel
		}
	}
	if maxRank <= tierLabel {
		return tierOther
	}
	bodyLower := d.prepFlags&prepBodyLower != 0
	if containsFoldStr(d.bodyText, bodyLower, w) {
		return tierBody
	}
	return tierOther
}

func isWordRune(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }

func hasWholeWord(s, w string, wordOnly bool) bool {
	if !wordOnly || w == "" || len(w) > len(s) {
		return false
	}
	for off := 0; off <= len(s)-len(w); {
		idx := strings.Index(s[off:], w)
		if idx < 0 {
			return false
		}
		pos := off + idx
		beforeOK := pos == 0
		if !beforeOK {
			if b := s[pos-1]; b < utf8.RuneSelf {
				beforeOK = !isASCIIWordByte(b)
			} else {
				r, _ := utf8.DecodeLastRuneInString(s[:pos])
				beforeOK = !isWordRune(r)
			}
		}
		end := pos + len(w)
		afterOK := end == len(s)
		if !afterOK {
			if b := s[end]; b < utf8.RuneSelf {
				afterOK = !isASCIIWordByte(b)
			} else {
				r, _ := utf8.DecodeRuneInString(s[end:])
				afterOK = !isWordRune(r)
			}
		}
		if beforeOK && afterOK {
			return true
		}
		if s[pos] < utf8.RuneSelf {
			off = pos + 1
		} else {
			_, sz := utf8.DecodeRuneInString(s[pos:])
			off = pos + sz
		}
	}
	return false
}

func hasWholeWordFold(s string, sLower bool, w compiledRankWord) bool {
	if !w.wordOnly || w.text == "" || len(w.text) > len(s) {
		return false
	}
	if sLower {
		return hasWholeWord(s, w.text, w.wordOnly)
	}
	if !w.lowerASCII {
		return false
	}
	for off := 0; off <= len(s)-len(w.text); {
		idx := indexFoldASCII(s[off:], w.text)
		if idx < 0 {
			return false
		}
		pos := off + idx
		beforeOK := pos == 0 || !isASCIIWordByte(s[pos-1])
		end := pos + len(w.text)
		afterOK := end == len(s) || !isASCIIWordByte(s[end])
		if beforeOK && afterOK {
			return true
		}
		off = pos + 1
	}
	return false
}

func rankOfBound(words []compiledRankWord, d *SearchDoc, maxRank int) int {
	if len(words) == 0 {
		return tierNone
	}
	worst := 0
	for i := range words {
		t := wordTierBound(words[i], d, maxRank)
		if t > maxRank {
			return t
		}
		if t > worst {
			worst = t
		}
	}
	return worst
}

func resultOf(q query.Query, rankWords []compiledRankWord, h hit, st SearchDomain) SearchResult {
	d := h.doc
	r := SearchResult{Domain: d.Domain, Kind: d.Kind, ID: d.ID, Label: d.Label(), Title: Sanitize(cutRunes(d.Title, MaxSearchTitle)), Meta: Sanitize(cutRunes(d.Meta, MaxSearchTitle)),
		Status: Sanitize(d.Status), Matched: make([]string, 0, len(q.Words)+len(q.Preds)), Rank: h.rank, Stale: st.Stale, Age: ""}
	if d.Target != "" && d.Target != d.ID {
		r.Target = d.Target
	}
	if st.Stale {
		r.Age = st.Age
	}
	add := func(f string) {
		if !slices.Contains(r.Matched, f) {
			r.Matched = append(r.Matched, f)
		}
	}
	var snippetWord string
	for i, w := range q.Words {
		switch wordTierBound(rankWords[i], d, tierOther) {
		case tierID, tierIDPrefix:
			add("id")
		case tierTitleWord, tierTitle:
			add("title")
		case tierLabel:
			add("label")
		case tierBody:
			add("body")
			if snippetWord == "" {
				snippetWord = w.Text
			}
		default:
			add("title") // a short word that matched as a subsequence of the title or id
		}
	}
	for _, p := range q.Preds {
		add(p.Field)
	}
	if snippetWord != "" && !slices.Contains(r.Matched, "title") && !slices.Contains(r.Matched, "id") {
		r.Snippet = snippetAround(d.Body, snippetWord)
	}
	return r
}

// Label is the id as a person reads it: a board message or thread has a hash in front.
func (d *SearchDoc) Label() string {
	switch d.Kind {
	case KindThread, KindMessage, KindBoardTask:
		return "#" + Sanitize(d.Ref)
	}
	return Sanitize(d.Ref)
}

// snippetAround is about 48 characters of body around the first occurrence of word, on one line.
// It works on one rune slice and folds case per rune, so a character whose lower-case form has a
// different byte length can never skew a position: no offset of one string indexes another.
func snippetAround(body, word string) string {
	br := []rune(body)
	if len(br) > MaxSearchBody { // what is searched is what is excerpted
		br = br[:MaxSearchBody]
	}
	r := []rune(strings.Join(strings.Fields(Sanitize(string(br))), " "))
	w := foldRunes([]rune(word))
	at := indexRunes(foldRunes(r), w)
	if at < 0 {
		at = 0
	}
	mend := min(len(r), at+len(w))
	start := max(0, at-16)
	end := max(min(len(r), start+48), mend)            // never cut the match itself
	for start > 0 && start < at && r[start-1] != ' ' { // begin and end on word boundaries
		start++
	}
	for end < len(r) && end > mend && r[end] != ' ' {
		end--
	}
	s := strings.TrimSpace(string(r[start:end]))
	if start > 0 {
		s = "…" + s
	}
	if end < len(r) {
		s += "…"
	}
	return s
}

func foldRunes(r []rune) []rune {
	out := make([]rune, len(r))
	for i, c := range r {
		out[i] = unicode.ToLower(c)
	}
	return out
}

// indexRunes is the index of the first occurrence of sub in s, or -1.
func indexRunes(s, sub []rune) int {
	if len(sub) == 0 {
		return -1
	}
	for i := 0; i+len(sub) <= len(s); i++ {
		if slices.Equal(s[i:i+len(sub)], sub) {
			return i
		}
	}
	return -1
}

// firstLineOf is the first non-empty line of s.
func firstLineOf(s string) string {
	l, _, _ := strings.Cut(strings.TrimSpace(s), "\n")
	return strings.TrimSpace(l)
}

func parseWhen(s string) time.Time {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return time.Time{}
	}
	return t
}

func joinMeta(parts ...string) string {
	var out []string
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return strings.Join(out, " · ")
}

// BoardSearchDocs are the threads, their latest replies and the open tasks of a board read.
func BoardSearchDocs(r BoardReport) []SearchDoc {
	out := make([]SearchDoc, 0, len(r.Threads)*2+len(r.Tasks))
	for _, t := range r.Threads {
		upd := parseWhen(t.Root.At)
		reps := ""
		if t.Replies > 0 {
			reps = Count(t.Replies, "reply", "replies")
		}
		if t.Last != nil {
			if l := parseWhen(t.Last.At); l.After(upd) {
				upd = l
			}
		}
		out = append(out, SearchDoc{Domain: DomainBoard, Kind: KindThread, ID: "t:" + t.Root.ID, Ref: t.Root.ID,
			Title: firstLineOf(t.Root.Text), Body: t.Root.Text, Who: t.Root.Author, Channel: t.Root.Channel, Updated: upd,
			Meta: joinMeta(t.Root.Channel, t.Root.Author, reps)})
		if t.Last != nil {
			out = append(out, SearchDoc{Domain: DomainBoard, Kind: KindMessage, ID: "m:" + t.Last.ID, Target: "t:" + t.Root.ID, Ref: t.Last.ID,
				Title: firstLineOf(t.Last.Text), Body: t.Last.Text, Who: t.Last.Author, Channel: t.Root.Channel, Updated: parseWhen(t.Last.At),
				Meta: joinMeta("reply", t.Last.Author, "#"+t.Root.ID)})
		}
	}
	for _, t := range r.Tasks {
		who := t.Claimant
		out = append(out, SearchDoc{Domain: DomainBoard, Kind: KindBoardTask, ID: "k:" + t.ID, Ref: t.ID, Title: firstLineOf(t.Text), Body: t.Text,
			Status: t.State, Who: who, Channel: t.Channel, Meta: joinMeta("task", t.State, who, t.Channel)})
	}
	return out
}

// LeasesSearchDocs are the leases of a leases read.
func LeasesSearchDocs(r LeasesReport) []SearchDoc {
	out := make([]SearchDoc, 0, len(r.Leases))
	for _, l := range r.Leases {
		meta := string(l.State)
		switch l.State {
		case LeaseHeld:
			meta = joinMeta("held by "+orDashStr(l.Holder), "expires "+l.Expiry())
		case LeaseStale:
			meta = joinMeta("stale", "last holder "+orDashStr(l.Holder))
		}
		out = append(out, SearchDoc{Domain: DomainLeases, Kind: KindLease, ID: l.Resource, Ref: l.Resource, Title: l.Resource,
			Status: string(l.State), Who: l.Holder, Stale: l.State == LeaseStale, Expires: parseWhen(l.ExpiresAt), Meta: meta})
	}
	return out
}

func orDashStr(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

// QueuesSearchDocs are the runs, queued items, attention items and history of a queues read.
func QueuesSearchDocs(r QueuesReport) []SearchDoc {
	out := make([]SearchDoc, 0, len(r.Runs)+len(r.Queue)+len(r.Attention)+len(r.History))
	for _, x := range r.Runs {
		title := cmp.Or(x.Workflow, x.Phase, "run")
		out = append(out, SearchDoc{Domain: DomainQueues, Kind: KindRun, ID: x.Issue, Ref: x.Issue, Title: title, Status: string(x.State),
			Who: x.Machine, Phase: x.Phase, Workflow: x.Workflow, Stale: x.Stalled,
			Meta: joinMeta(string(x.State), x.Phase, x.Machine, map[bool]string{true: "stalled"}[x.Stalled])})
	}
	for _, x := range r.Queue {
		st := "ready"
		if x.Blocked {
			st = "blocked"
		}
		out = append(out, SearchDoc{Domain: DomainQueues, Kind: KindQueued, ID: x.ID, Ref: x.ID, Title: x.Title, Status: st, Meta: joinMeta("queued", st)})
	}
	for _, x := range r.Attention {
		out = append(out, SearchDoc{Domain: DomainQueues, Kind: KindAttention, ID: x.Issue, Ref: x.Issue, Title: x.Reason, Body: x.Detail, Meta: "needs attention"})
	}
	for _, x := range r.History {
		out = append(out, SearchDoc{Domain: DomainQueues, Kind: KindHistory, ID: x.Issue, Ref: x.Issue, Title: x.Title, Status: x.Outcome,
			Updated: parseWhen(x.UpdatedAt), Meta: joinMeta("history", x.Outcome)})
	}
	return out
}

// AgentsSearchDocs are the agents of an agents read. Status is the state, Who the harness; the
// repository, branch and directory are searchable text.
func AgentsSearchDocs(r AgentsReport) []SearchDoc {
	out := make([]SearchDoc, 0, len(r.Agents))
	for _, a := range r.Agents {
		title := a.Task
		if title == "" {
			title = a.Title()
		}
		where := a.Repo
		if a.Branch != "" {
			where += "@" + a.Branch
		}
		out = append(out, SearchDoc{Domain: DomainAgents, Kind: KindAgent, ID: a.ID, Ref: a.ID, Title: title,
			Body: strings.Join([]string{a.Title(), a.Repo, a.Branch, a.Cwd, a.Model}, " "), Status: string(a.State), Who: a.Title(),
			Updated: parseWhen(a.LastActivity), Meta: joinMeta(a.Title(), string(a.State), where)})
	}
	return out
}
