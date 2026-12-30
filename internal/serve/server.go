// Package serve is `abacus serve --stdio`: a long-lived JSON-RPC 2.0 server, one message per line on
// stdin and stdout, no network port. It exposes the typed reports core already prints and the same
// gated writes (plan, then a single-use apply) to a native client. This file is the transport: framing,
// limits, request ids, cancellation, deadlines, concurrency and shutdown. engine.go holds the methods.
package serve

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/andrew-bierman/abacus/internal/core"
)

// Limits bound what one client can ask. A zero field takes its default.
type Limits struct {
	MaxRequestBytes  int           // one request line
	MaxResponseBytes int           // one result
	MaxDepth         int           // JSON nesting
	MaxInFlight      int           // requests being served at once
	MaxQueued        int           // requests past MaxInFlight that wait their turn before "busy"
	MaxPlans         int           // plans held for apply
	DefaultDeadline  time.Duration // per request, when the client names none
	MaxDeadline      time.Duration // the most a client may ask for
}

func (l Limits) withDefaults() Limits {
	def := func(p *int, v int) {
		if *p <= 0 {
			*p = v
		}
	}
	def(&l.MaxRequestBytes, 1<<20)
	def(&l.MaxResponseBytes, 16<<20)
	def(&l.MaxDepth, 32)
	def(&l.MaxInFlight, 8)
	def(&l.MaxQueued, 32)
	def(&l.MaxPlans, 64)
	if l.DefaultDeadline <= 0 {
		l.DefaultDeadline = 30 * time.Second
	}
	if l.MaxDeadline <= 0 {
		l.MaxDeadline = 10 * time.Minute
	}
	return l
}

// busyRetryAfterMS is the retry_after_ms of a "busy" refusal.
const busyRetryAfterMS = 250

var (
	errCancelled = errors.New("request cancelled")
	errClosed    = errors.New("server closed")
)

type handler func(ctx context.Context, params json.RawMessage) (any, error)

type method struct {
	fn handler
	// domain names the one-read-at-a-time lock this method takes (the TUI rule: one in-flight read per
	// domain); "" takes none.
	domain string
	// deadline is the default for this method when the client names none; 0 means Limits.DefaultDeadline.
	deadline time.Duration
	// inline methods run on the reading goroutine, so their order against the next line is fixed.
	inline bool
	// write marks a method that may write: shutdown lets it finish (up to the grace) instead of cancelling it.
	write bool
}

type request struct {
	JSONRPC    string          `json:"jsonrpc"`
	ID         json.RawMessage `json:"id"`
	Method     string          `json:"method"`
	Params     json.RawMessage `json:"params"`
	DeadlineMS *int64          `json:"deadline_ms"`
}

type call struct {
	cancel  context.CancelCauseFunc
	write   bool
	release func() // frees its id and its place among the accepted requests, once
}

type outMsg struct {
	b     []byte
	held  int    // the bytes it took from the queue's budget (0 for a small one)
	topic string // set for a notification: its key in pendingN (noticeKey), under which it is coalesced
}

// Server serves one client on one pair of streams.
type Server struct {
	cfg Config
	lim Limits
	eng *Engine
	ms  map[string]method

	root       context.Context
	cancelRoot context.CancelCauseFunc

	mu          sync.Mutex
	closing     bool
	inflight    map[string]*call
	wg          sync.WaitGroup
	pendingN    map[string]*core.ServeNotice // by noticeKey: the notifications queued, still open to merging
	active      int                          // accepted requests that are not inline: running or waiting for a slot
	seq         map[string]uint64
	initialized atomic.Bool

	locks map[string]chan struct{}
	slots *fifoSem // one per request being served; the others wait here, strictly in arrival order

	out        chan outMsg
	queue      byteBudget // what the big answers in out may hold together
	flush      chan struct{}
	writerDone chan struct{}
	finished   chan struct{}
	stalled    chan struct{} // closed when a write has been stuck too long
	stallOnce  sync.Once
	born       time.Time             // the start of writing's clock: monotonic, so neither sleep nor a clock change reads as a stall
	writing    atomic.Int64          // when the current write began, in nanoseconds after born (plus one); 0 when none
	failure    atomic.Pointer[error] // why the server stopped, if not asked to; the first reason is kept
}

// New builds a server. The engine is built from cfg; nothing is read until a request asks.
func New(cfg Config) *Server {
	cfg = cfg.withDefaults()
	s := &Server{born: time.Now(), cfg: cfg, lim: cfg.Limits, inflight: map[string]*call{}, pendingN: map[string]*core.ServeNotice{}, slots: newFifoSem(cfg.Limits.MaxInFlight), seq: map[string]uint64{},
		out: make(chan outMsg, 256), flush: make(chan struct{}), writerDone: make(chan struct{}), finished: make(chan struct{}), stalled: make(chan struct{})}
	s.eng = newEngine(cfg, s.notify)
	s.ms = s.eng.methods()
	s.ms["initialize"] = method{fn: s.initialize, inline: true}
	s.locks = map[string]chan struct{}{}
	for _, d := range []string{"meta", "tasks", "board", "leases", "queues", "agents", "workspace", "setup", "search", "config"} {
		s.locks[d] = make(chan struct{}, 1)
	}
	return s
}

// Serve reads requests from in and writes responses to out until the client sends shutdown, in is
// closed, parent ends or the client stops reading. It returns nil for the first three.
func (s *Server) Serve(parent context.Context, in io.Reader, out io.Writer) error {
	s.root, s.cancelRoot = context.WithCancelCause(context.WithoutCancel(parent))
	defer s.cancelRoot(errClosed)
	s.eng.attach(s.root)
	go s.writer(out)
	go s.watchStall()
	go func() {
		select {
		case <-parent.Done():
			s.drain(nil)
		case <-s.finished:
		}
	}()
	go func() {
		s.readLoop(in)
		s.drain(nil) // the client closed its end
	}()
	<-s.finished
	if err := s.failure.Load(); err != nil {
		return *err
	}
	return nil
}

// fail stops the server for a reason that is not the client's own request.
func (s *Server) fail(err error) {
	s.failure.CompareAndSwap(nil, &err)
	s.drain(nil)
}

// settleGrace is how long the end of the server waits for its cancelled watchers. Killing a tool takes milliseconds;
// a provider that does not heed its context must not keep the process.
const settleGrace = 2 * time.Second

// drain stops accepting requests, cancels the reads, gives writes in flight WriteGrace to finish (a
// cancelled write is a result unknown), runs then (the shutdown reply), waits for the watchers to stop and ends the
// server.
func (s *Server) drain(then func()) bool {
	s.mu.Lock()
	if s.closing {
		s.mu.Unlock()
		return false
	}
	s.closing = true
	s.eng.closing.Store(true)
	for _, c := range s.inflight {
		if !c.write {
			c.cancel(errClosed)
		}
	}
	s.mu.Unlock()
	go func() {
		grace := time.AfterFunc(s.cfg.WriteGrace, func() {
			s.mu.Lock()
			for _, c := range s.inflight {
				c.cancel(errClosed)
			}
			s.mu.Unlock()
		})
		s.wg.Wait()
		grace.Stop()
		if then != nil {
			then()
		}
		s.cancelRoot(errClosed)
		close(s.flush)
		select { // a writer stuck in a write that never returns is abandoned
		case <-s.writerDone:
		case <-s.stalled:
		}
		s.eng.settle(settleGrace)
		close(s.finished)
	}()
	return true
}

// ---- output ----

func (s *Server) writer(out io.Writer) {
	defer close(s.writerDone)
	dead := false
	write := func(m outMsg) {
		if m.topic != "" { // a notification is made as it is written, so changes that arrived while it waited are in it
			s.mu.Lock()
			n := s.pendingN[m.topic]
			delete(s.pendingN, m.topic)
			s.mu.Unlock()
			if n == nil {
				return
			}
			m.b = noticeBytes(*n)
		}
		defer s.queue.release(m.held)
		if dead {
			return
		}
		s.writing.Store(int64(time.Since(s.born)) + 1) // never 0, which means not writing
		_, err := out.Write(append(m.b, '\n'))
		s.writing.Store(0)
		if err != nil { // the client is gone: keep draining so no sender blocks, and stop
			dead = true
			s.fail(fmt.Errorf("the client stopped reading: %w", err))
		}
	}
	for {
		select {
		case m := <-s.out:
			write(m)
		case <-s.flush:
			for {
				select {
				case m := <-s.out:
					write(m)
				default:
					return
				}
			}
		}
	}
}

// watchStall ends the server when one write has been blocked longer than WriteStall: a client that
// does not read must not hold every response, and the process, forever.
func (s *Server) watchStall() {
	t := time.NewTicker(max(s.cfg.WriteStall/4, time.Millisecond))
	defer t.Stop()
	for {
		select {
		case <-s.finished:
			return
		case <-t.C:
			if at := s.writing.Load(); at != 0 && time.Since(s.born)-time.Duration(at) > s.cfg.WriteStall {
				s.stallOnce.Do(func() { close(s.stalled) })
				s.fail(errors.New("the client did not read for " + s.cfg.WriteStall.String()))
				return
			}
		}
	}
}

// smallAnswer is the size up to which an answer is queued whatever the queue holds: the message count bounds
// those, and an error or a handshake, which the reading goroutine sends, never waits behind a big result.
const smallAnswer = 64 << 10

// byteBudget bounds the bytes of the big answers waiting to be written. Without it a client that sends requests and
// reads no answers could have a full queue of whole task lists held for it.
type byteBudget struct {
	mu    sync.Mutex
	held  int
	freed chan struct{} // closed when bytes are let go, nil when nobody waits
}

// take adds n bytes when they fit in max or nothing else is held; else it returns what to wait for.
func (q *byteBudget) take(n, max int) <-chan struct{} {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.held == 0 || q.held+n <= max {
		q.held += n
		return nil
	}
	if q.freed == nil {
		q.freed = make(chan struct{})
	}
	return q.freed
}

func (q *byteBudget) release(n int) {
	if n == 0 {
		return
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	q.held -= n
	if q.freed != nil {
		close(q.freed)
		q.freed = nil
	}
}

// send queues a response. It waits for room (a response is never dropped) unless the server has ended.
func (s *Server) send(b []byte) {
	held := 0
	for len(b) > smallAnswer {
		wait := s.queue.take(len(b), s.lim.MaxResponseBytes)
		if wait == nil {
			held = len(b)
			break
		}
		select {
		case <-wait:
		case <-s.writerDone:
			return
		case <-s.stalled:
			return
		}
	}
	select {
	case s.out <- outMsg{b: b, held: held}:
	case <-s.writerDone:
	case <-s.stalled:
	}
}

// maxNoticeIDs bounds the ids one notification lists; past it the notice says "full" (refetch the topic).
const maxNoticeIDs = 256

// notify queues a notification without ever waiting. While one for the topic is still queued, another is
// merged into it (its ids are added, or it becomes "full"), so the client's single refetch covers both and a
// client that refetches only the listed ids misses nothing. A full queue reports false so the watcher tries
// again at its next look. Nothing is dropped silently.
func (s *Server) notify(n core.ServeNotice) bool {
	if n.Kind != "ids" || len(n.ChangedIDs) > maxNoticeIDs {
		n.Kind, n.ChangedIDs = "full", nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closing {
		return true
	}
	key := noticeKey(n)
	if p := s.pendingN[key]; p != nil {
		if n.Fingerprint != "" {
			p.Fingerprint = n.Fingerprint
		}
		if p.Kind == "ids" && n.Kind == "ids" {
			p.ChangedIDs = mergeIDs(p.ChangedIDs, n.ChangedIDs)
		}
		if p.Kind != "ids" || n.Kind != "ids" || len(p.ChangedIDs) > maxNoticeIDs {
			p.Kind, p.ChangedIDs = "full", nil
		}
		return true
	}
	s.seq[n.Topic]++
	n.Seq = s.seq[n.Topic]
	select {
	case s.out <- outMsg{topic: key}:
		s.pendingN[key] = &n
		return true
	default:
		s.seq[n.Topic]--
		return false
	}
}

// noticeKey is what a queued notification is coalesced under: its topic, since "something changed, refetch" said
// twice is said once. An "engine" notice is different: its reason is the message (the tools are ready, a watcher
// stopped and must be subscribed again), so only one with the same reason is the same notice.
func noticeKey(n core.ServeNotice) string {
	if n.Topic == "engine" {
		return n.Topic + "\x00" + n.Reason
	}
	return n.Topic
}

func mergeIDs(a, b []string) []string {
	total := len(a) + len(b)
	if total <= 8 {
		out := make([]string, 0, total)
		for _, id := range a {
			if !slices.Contains(out, id) {
				out = append(out, id)
			}
		}
		for _, id := range b {
			if !slices.Contains(out, id) {
				out = append(out, id)
			}
		}
		slices.Sort(out)
		return out
	}
	seen := make(map[string]struct{}, min(total, maxNoticeIDs+1))
	out := make([]string, 0, min(total, maxNoticeIDs+1))
	for _, id := range a {
		if _, ok := seen[id]; !ok {
			seen[id] = struct{}{}
			out = append(out, id)
			if len(out) > maxNoticeIDs {
				return out
			}
		}
	}
	for _, id := range b {
		if _, ok := seen[id]; !ok {
			seen[id] = struct{}{}
			out = append(out, id)
			if len(out) > maxNoticeIDs {
				return out
			}
		}
	}
	slices.Sort(out)
	return out
}

var (
	replyPrefix      = []byte(`{"jsonrpc":"2.0","id":`)
	replyResultField = []byte(`,"result":`)
	replyErrorField  = []byte(`,"error":`)
	nullIDBytes      = []byte("null")
	trueBytes        = []byte("true")
)

func noticeBytes(n core.ServeNotice) []byte {
	b, _ := json.Marshal(struct {
		JSONRPC string           `json:"jsonrpc"`
		Method  string           `json:"method"`
		Params  core.ServeNotice `json:"params"`
	}{"2.0", noticeMethod(n.Topic), n})
	return b
}

// noticeMethod is the method of a notification: tasks.changed, workspace.changed, agents.changed, engine.degraded.
func noticeMethod(topic string) string {
	if topic == "engine" {
		return "engine.degraded"
	}
	return topic + ".changed"
}

func (s *Server) reply(id json.RawMessage, result []byte) {
	if len(result) > s.lim.MaxResponseBytes {
		s.replyError(id, failErr(core.CodeFailed, "the result is larger than %d bytes: narrow the request (a query or a smaller limit)", s.lim.MaxResponseBytes))
		return
	}
	idBytes := idOrNull(id)
	// Reserve 1 spare byte past '}' so writer's append(m.b, '\n') writes in place without copying large payloads.
	b := make([]byte, 0, len(replyPrefix)+len(idBytes)+len(replyResultField)+len(result)+2)
	b = append(b, replyPrefix...)
	b = append(b, idBytes...)
	b = append(b, replyResultField...)
	b = append(b, result...)
	b = append(b, '}')
	s.send(b)
}

func (s *Server) replyError(id json.RawMessage, e *apiError) {
	body, _ := json.Marshal(struct {
		Code    int                 `json:"code"`
		Message string              `json:"message"`
		Data    core.ServeErrorData `json:"data"`
	}{e.rpc, core.Sanitize(e.msg), e.data()})
	idBytes := idOrNull(id)
	b := make([]byte, 0, len(replyPrefix)+len(idBytes)+len(replyErrorField)+len(body)+2)
	b = append(b, replyPrefix...)
	b = append(b, idBytes...)
	b = append(b, replyErrorField...)
	b = append(b, body...)
	b = append(b, '}')
	s.send(b)
}

func idOrNull(id json.RawMessage) []byte {
	if len(id) == 0 {
		return nullIDBytes
	}
	return id
}

// ---- input ----

// readLoop reads newline-delimited requests. A line longer than MaxRequestBytes is read to its end
// and thrown away (never buffered past the limit), and answered with one error.
func (s *Server) readLoop(in io.Reader) {
	br := bufio.NewReaderSize(in, 64<<10)
	var buf []byte
	discarding := false
	for {
		chunk, err := br.ReadSlice('\n')
		if err == nil && len(buf) == 0 && !discarding {
			if len(chunk) > s.lim.MaxRequestBytes+1 { // +1: the newline
				s.replyError(nil, &apiError{rpc: rpcInvalidRequest, code: core.CodeUsage, msg: fmt.Sprintf("the request is larger than %d bytes", s.lim.MaxRequestBytes)})
			} else {
				s.handleLine(chunk)
			}
			continue
		}
		if len(chunk) > 0 && !discarding {
			if len(buf)+len(chunk) > s.lim.MaxRequestBytes+1 { // +1: the newline
				discarding, buf = true, nil
			} else {
				buf = append(buf, chunk...)
			}
		}
		switch {
		case err == nil:
			if discarding {
				s.replyError(nil, &apiError{rpc: rpcInvalidRequest, code: core.CodeUsage, msg: fmt.Sprintf("the request is larger than %d bytes", s.lim.MaxRequestBytes)})
				discarding = false
			} else {
				s.handleLine(buf)
			}
			buf = buf[:0]
		case errors.Is(err, bufio.ErrBufferFull):
		default: // EOF or a read error: an unterminated last line is not a request
			return
		}
	}
}

// maxDepth is the deepest nesting of arrays and objects in valid JSON.
func maxDepth(b []byte) int {
	depth, deepest, inStr, esc := 0, 0, false, false
	for _, c := range b {
		switch {
		case inStr:
			switch {
			case esc:
				esc = false
			case c == '\\':
				esc = true
			case c == '"':
				inStr = false
			}
		case c == '"':
			inStr = true
		case c == '{' || c == '[':
			depth++
			deepest = max(deepest, depth)
		case c == '}' || c == ']':
			depth--
		}
	}
	return deepest
}

// parseID accepts a string of at most 128 bytes or an integer; null, fractions and anything else are refused.
// It returns the canonical form, so "a" and "\u0061", or 0 and -0, are the same id for the in-flight
// table and for cancellation.
func parseID(raw json.RawMessage) (string, bool) {
	if len(raw) == 0 {
		return "", false
	}
	switch raw[0] {
	case '"':
		if len(raw) >= 2 && raw[len(raw)-1] == '"' && len(raw)-2 <= 128 && isSimpleCanonicalJSONString(raw[1:len(raw)-1]) {
			return string(raw), true
		}
		var s string
		if json.Unmarshal(raw, &s) != nil || len(s) > 128 {
			return "", false
		}
		b, _ := json.Marshal(s)
		return string(b), true
	case '-', '0', '1', '2', '3', '4', '5', '6', '7', '8', '9':
		n, err := strconv.ParseInt(string(raw), 10, 64)
		if err != nil || n > 1<<53 || n < -(1<<53) {
			return "", false
		}
		return strconv.FormatInt(n, 10), true
	}
	return "", false
}

// isSimpleCanonicalJSONString reports whether inner (the bytes between JSON quotes) contains only
// printable ASCII characters that json.Marshal emits verbatim without escaping.
func isSimpleCanonicalJSONString(inner []byte) bool {
	for _, c := range inner {
		if c < 0x20 || c >= 0x7f || c == '\\' || c == '"' || c == '<' || c == '>' || c == '&' {
			return false
		}
	}
	return true
}

func (s *Server) handleLine(line []byte) {
	line = bytes.TrimSpace(line)
	if len(line) == 0 {
		return
	}
	bad := func(rpc int, format string, a ...any) {
		s.replyError(nil, &apiError{rpc: rpc, code: core.CodeUsage, msg: fmt.Sprintf(format, a...)})
	}
	switch {
	case !utf8.Valid(line) || !json.Valid(line):
		bad(rpcParse, "the request is not valid JSON")
		return
	case line[0] == '[':
		bad(rpcInvalidRequest, "batch requests are not supported: send one request per line")
		return
	case line[0] != '{':
		bad(rpcInvalidRequest, "a request is a JSON object")
		return
	case maxDepth(line) > s.lim.MaxDepth:
		bad(rpcInvalidRequest, "the request is nested deeper than %d levels", s.lim.MaxDepth)
		return
	}
	var req request
	dec := json.NewDecoder(bytes.NewReader(line))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		var te *json.UnmarshalTypeError
		if _, ok := parseID(req.ID); ok && errors.As(err, &te) { // one member has the wrong type, and the id is known: the caller is waiting under it
			ae := &apiError{rpc: rpcInvalidRequest, code: core.CodeUsage, msg: "not a JSON-RPC 2.0 request: " + core.Sanitize(err.Error())}
			if te.Field == "deadline_ms" {
				ae = usageErr("deadline_ms is 1 to %d", s.lim.MaxDeadline.Milliseconds())
			}
			s.replyError(req.ID, ae)
			return
		}
		bad(rpcInvalidRequest, "not a JSON-RPC 2.0 request: %s", core.Sanitize(err.Error()))
		return
	}
	hasID := len(req.ID) > 0
	key, okID := parseID(req.ID)
	if hasID && !okID {
		bad(rpcInvalidRequest, "the id is a string of at most 128 bytes or an integer")
		return
	}
	fail := func(e *apiError) {
		if hasID {
			s.replyError(req.ID, e)
		}
	}
	if req.JSONRPC != "2.0" || req.Method == "" {
		fail(&apiError{rpc: rpcInvalidRequest, code: core.CodeUsage, msg: `a request needs "jsonrpc":"2.0" and a method`})
		if !hasID {
			bad(rpcInvalidRequest, `a request needs "jsonrpc":"2.0" and a method`)
		}
		return
	}
	if !hasID { // a notification from the client: only cancel exists, and nothing answers it
		if req.Method == "$/cancelRequest" {
			s.cancelRequest(req.Params)
		}
		return
	}
	m, ok := s.ms[req.Method]
	switch {
	case req.Method == "shutdown":
		s.shutdown(req.ID)
		return
	case !s.initialized.Load() && req.Method != "initialize":
		fail(&apiError{rpc: rpcNotInitialized, code: core.CodeRefused, msg: "send initialize first"})
		return
	case !ok:
		fail(&apiError{rpc: rpcMethodNotFound, code: core.CodeUsage, msg: "unknown method " + strconv.Quote(core.Sanitize(truncate(req.Method, 64)))})
		return
	}
	deadline := s.lim.DefaultDeadline
	if m.deadline > 0 {
		deadline = m.deadline
	}
	if req.DeadlineMS != nil {
		ms := *req.DeadlineMS // checked before it is multiplied: a huge value must not wrap into the range
		if ms <= 0 || ms > s.lim.MaxDeadline.Milliseconds() {
			fail(usageErr("deadline_ms is 1 to %d", s.lim.MaxDeadline.Milliseconds()))
			return
		}
		deadline = time.Duration(ms) * time.Millisecond
	}
	var params json.RawMessage
	if len(req.Params) > 0 && !bytes.Equal(req.Params, []byte("null")) {
		if req.Params[0] != '{' {
			fail(usageErr("params is an object"))
			return
		}
		params = req.Params
	}
	s.mu.Lock()
	switch {
	case s.closing:
		s.mu.Unlock()
		fail(&apiError{rpc: rpcInvalidRequest, code: core.CodeRefused, msg: "the server is shutting down"})
		return
	case s.inflight[key] != nil:
		s.mu.Unlock()
		fail(&apiError{rpc: rpcInvalidRequest, code: core.CodeUsage, msg: "a request with this id is still in flight"})
		return
	case !m.inline && s.active >= s.lim.MaxInFlight+s.lim.MaxQueued:
		s.mu.Unlock()
		fail(&apiError{rpc: rpcServer, code: core.CodeBusy, retryAfterMS: busyRetryAfterMS,
			msg: fmt.Sprintf("the server is busy: %d requests are being served and %d are waiting (nothing ran): try again in %d ms", s.lim.MaxInFlight, s.lim.MaxQueued, busyRetryAfterMS)})
		return
	}
	var tk *ticket
	if !m.inline {
		s.active++
		tk = s.slots.enqueue() // the place in line is taken here, on the reading goroutine, so it is the order the lines arrived in
	}
	ctx, cancel := context.WithCancelCause(withArrival(s.root, time.Now()))
	c := &call{cancel: cancel} // a write is marked only once it holds a slot (see run)
	s.inflight[key] = c
	s.wg.Add(1)
	s.mu.Unlock()
	c.release = sync.OnceFunc(func() {
		s.mu.Lock()
		delete(s.inflight, key)
		if !m.inline {
			s.active--
		}
		s.mu.Unlock()
	})
	run := func() {
		defer func() {
			c.release()
			cancel(nil)
			s.wg.Done()
		}()
		s.run(ctx, c, tk, req.ID, m, params, deadline)
	}
	if m.inline {
		run()
	} else {
		go run()
	}
}

func truncate(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

func (s *Server) cancelRequest(params json.RawMessage) {
	var p struct {
		ID json.RawMessage `json:"id"`
	}
	if json.Unmarshal(params, &p) != nil {
		return
	}
	key, ok := parseID(p.ID)
	if !ok {
		return
	}
	s.mu.Lock()
	c := s.inflight[key]
	s.mu.Unlock()
	if c != nil {
		c.cancel(errCancelled)
	}
}

// run serves one request: it takes the method's domain lock, runs it under its deadline, and answers.
func (s *Server) run(ctx context.Context, c *call, tk *ticket, id json.RawMessage, m method, params json.RawMessage, deadline time.Duration) {
	ctx, stop := context.WithTimeout(ctx, deadline)
	defer stop()
	// The id and its place are free before the answer is sent: a client may use either again as soon as it reads it.
	done := func() {
		if c.release != nil {
			c.release()
		}
	}
	if !m.inline { // past MaxInFlight a request waits here, in arrival order, under its own deadline
		if !s.slots.wait(ctx, tk) {
			done()
			s.replyError(id, s.classify(ctx, ctx.Err()))
			return
		}
		defer s.slots.release()
		if m.write {
			// Only a write that holds a slot is a write in flight, which shutdown lets finish; one still
			// waiting was cancelled by shutdown (drain cancels every call not yet marked), so it never gets here.
			s.mu.Lock()
			c.write = true
			s.mu.Unlock()
		}
	}
	res, err := s.invoke(ctx, m, params)
	// A read (or a plan) whose request ended while it ran is answered "timeout", whatever it returned. Provider
	// detection gives up when the request does and reports the tools it did not hear from as "preparing"
	// (Engine.detected), so what the method made of that (a not_connected error, or a report that says "not
	// connected") is a guess, not an answer. A result that was whole just as the request ended cannot be told
	// from such a guess here, so it is "timeout" too: the client asked to stop waiting, and reads again. A write
	// is never answered this way: its outcome is the method's own (unknown_outcome, or what was written).
	if !m.write && ctx.Err() != nil {
		if p, ok := res.(core.ServePlan); ok && p.PlanID != "" {
			_ = s.eng.plans.cancel(p.PlanID) // its id is never delivered, so it is not left held until it expires
		}
		done()
		s.replyError(id, s.classify(ctx, ctx.Err()))
		return
	}
	if err != nil {
		done()
		s.replyError(id, s.classify(ctx, err))
		return
	}
	var b []byte
	var merr error
	if r, ok := res.(core.Report); ok { // version, doctor and status print the struct as it is (it carries its own schema_version)
		r.Demo = s.cfg.Demo
		b, merr = json.Marshal(r)
	} else {
		b, merr = core.ReportJSONCompact(res, s.cfg.Demo)
	}
	if merr != nil {
		done()
		s.replyError(id, failErr(core.CodeFailed, "the result could not be encoded"))
		return
	}
	done()
	s.reply(id, b)
}

func (s *Server) invoke(ctx context.Context, m method, params json.RawMessage) (res any, err error) {
	defer func() {
		if r := recover(); r != nil { // a bug in a method must not take the server down; the panic value may hold task text, so it is not logged
			s.logf("a request handler failed")
			res, err = nil, &apiError{rpc: rpcInternal, code: core.CodeFailed, msg: "internal error"}
		}
	}()
	if m.domain != "" && !keptRead(m, params) {
		lock := s.locks[m.domain]
		select {
		case lock <- struct{}{}:
			defer func() { <-lock }()
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	switch m.domain { // set before the read starts: see watchTasks
	case "tasks":
		s.eng.readTasks.Store(true)
	case "agents":
		s.eng.readAgents.Store(true)
	}
	return m.fn(ctx, params)
}

// keptRead reports a first-paint read of every project (cached): it runs no tracker read, only what memory and
// disk already hold, so it does not wait for the read in flight. That is how a client shows it filling in.
func keptRead(m method, params json.RawMessage) bool {
	if m.domain != "tasks" || len(params) == 0 || !bytes.Contains(params, trueBytes) {
		return false
	}
	var p struct {
		Cached bool   `json:"cached"`
		Scope  string `json:"scope"`
	}
	return json.Unmarshal(params, &p) == nil && p.Cached && p.Scope == "all"
}

// classify turns a method's error into the response: a cancel or a deadline is the closed code
// "timeout" (a read ran out of time or was cancelled), anything typed keeps its own code.
func (s *Server) classify(ctx context.Context, err error) *apiError {
	ae := fromErr(err)
	if ae.code == core.CodeTimeout && ctx.Err() != nil {
		out := &apiError{rpc: rpcServer, code: core.CodeTimeout, msg: "the request ran out of time", planID: ae.planID, digest: ae.digest, outcome: ae.outcome}
		switch cause := context.Cause(ctx); {
		case errors.Is(cause, errCancelled):
			out.rpc, out.msg = rpcCancelled, "the request was cancelled"
		case errors.Is(cause, errClosed):
			out.msg = "the server is shutting down"
		}
		if out.planID != "" { // the plan was claimed before the request ended, and nothing was written
			out.msg += " after its plan was claimed: nothing was written, and the plan is spent (plan again)"
		}
		return out
	}
	return ae
}

func (s *Server) shutdown(id json.RawMessage) {
	ok := []byte(`{"schema_version":1}`)
	if !s.drain(func() { s.reply(id, ok) }) { // already stopping: the answer is the same
		s.reply(id, ok)
	}
}

func (s *Server) initialize(_ context.Context, params json.RawMessage) (any, error) {
	var p struct {
		ProtocolVersion int `json:"protocol_version"`
		Client          *struct {
			Name    string `json:"name"`
			Version string `json:"version"`
		} `json:"client"`
	}
	if err := decodeParams(params, &p); err != nil {
		return nil, err
	}
	if p.ProtocolVersion != core.ServeProtocolVersion {
		return nil, failErr(core.CodeUnsupported, "this server speaks protocol version %d; the client asked for %d", core.ServeProtocolVersion, p.ProtocolVersion)
	}
	s.initialized.Store(true)
	s.eng.macClient.Store(p.Client != nil && p.Client.Name == "Abacus")
	if p.Client != nil && p.Client.Name == "Abacus" {
		s.eng.macVer.Store(core.Sanitize(p.Client.Version))
	}
	names := make([]string, 0, len(s.ms)+1)
	for n := range s.ms {
		names = append(names, n)
	}
	names = append(names, "shutdown")
	slices.Sort(names)
	return core.ServeInitialize{ProtocolVersion: core.ServeProtocolVersion, AbacusVersion: s.cfg.Version, Capabilities: core.ServeCapabilities{
		Methods: names, Notifications: []string{"tasks.changed", "workspace.changed", "agents.changed", "engine.degraded"}, Topics: topics,
		Limits: core.ServeLimits{MaxRequestBytes: s.lim.MaxRequestBytes, MaxResponseBytes: s.lim.MaxResponseBytes, MaxDepth: s.lim.MaxDepth,
			MaxInFlight: s.lim.MaxInFlight, MaxQueued: s.lim.MaxQueued, MaxPlans: s.lim.MaxPlans, PlanTTLSeconds: int(s.cfg.PlanTTL / time.Second),
			DefaultDeadlineMS: int(s.lim.DefaultDeadline / time.Millisecond), MaxDeadlineMS: int(s.lim.MaxDeadline / time.Millisecond)}},
		Contract: core.NewContract()}, nil
}

// logf writes one lifecycle line to the log. It never carries a request, a parameter or a result.
func (s *Server) logf(format string, a ...any) {
	if s.cfg.Log != nil {
		fmt.Fprintf(s.cfg.Log, "serve: "+format+"\n", a...)
	}
}

// fifoSem is a counting semaphore that hands out slots strictly in the order places in line were taken
// (enqueue), and in which a waiter that is cancelled or past its deadline never takes one. The place is taken by
// the goroutine that reads the requests, before the request's own goroutine exists, so the order does not depend
// on the scheduler.
type fifoSem struct {
	mu      sync.Mutex
	max     int
	running int
	waiters []*ticket
}

// ticket is a place in line; ch is closed when the slot is granted.
type ticket struct{ ch chan struct{} }

func newFifoSem(n int) *fifoSem { return &fifoSem{max: n} }

// enqueue takes the next place in line: a free slot is granted at once, else the ticket waits behind the others.
func (f *fifoSem) enqueue() *ticket {
	t := &ticket{ch: make(chan struct{})}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.running < f.max && len(f.waiters) == 0 {
		f.running++
		close(t.ch)
	} else {
		f.waiters = append(f.waiters, t)
	}
	return t
}

// wait blocks until t is granted; false means ctx ended first (a slot granted at the same moment is given back).
func (f *fifoSem) wait(ctx context.Context, t *ticket) bool {
	select {
	case <-t.ch:
		if ctx.Err() != nil { // both were ready: the end of the request wins
			f.release()
			return false
		}
		return true
	case <-ctx.Done():
		f.mu.Lock()
		for i, x := range f.waiters {
			if x == t {
				copy(f.waiters[i:], f.waiters[i+1:])
				f.waiters[len(f.waiters)-1] = nil
				f.waiters = f.waiters[:len(f.waiters)-1]
				f.mu.Unlock()
				return false
			}
		}
		f.mu.Unlock() // it was granted just now
		f.release()
		return false
	}
}

func (f *fifoSem) release() {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.waiters) > 0 { // the slot passes straight to the first waiter
		next := f.waiters[0]
		copy(f.waiters, f.waiters[1:])
		f.waiters[len(f.waiters)-1] = nil
		f.waiters = f.waiters[:len(f.waiters)-1]
		close(next.ch)
		return
	}
	f.running--
}
