package probes

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/andrew-bierman/abacus/internal/core"
)

const (
	defaultServerTTL     = 60 * time.Second
	producerFlightCapTTL = 30 * time.Second
)

// HostServerConfig configures the pure-Go HTTP probe host server (`abacus up`).
type HostServerConfig struct {
	Host              string
	ListenAddr        string
	BearerToken       string
	DefaultTTL        time.Duration
	Now               func() time.Time
	QuotaProducer     func(context.Context) (QuotaPayload, error)
	SpendProducer     func(context.Context) (SpendPayload, error)
	TasksProducer     func(context.Context) (TasksPayload, error)
	CardsProducer     func(context.Context) (CardPayload, error)
	CardsDeckProducer func(context.Context) ([]CardPayload, error)
	FactoryProducer   func(context.Context) (core.FactorySnapshot, error)
}

// PairInfo describes public host discovery metadata served at /pair and /v1/pair.
type PairInfo struct {
	Host         string   `json:"host"`
	AuthRequired bool     `json:"auth_required"`
	TTLSeconds   int      `json:"ttl_seconds"`
	Endpoints    []string `json:"endpoints"`
}

type cachedJSON struct {
	body      []byte
	etag      string
	expiresAt time.Time
}

type serverFlight struct {
	done  chan struct{}
	entry cachedJSON
	err   error
}

type endpointCache struct {
	mu     sync.Mutex
	cached *cachedJSON
	flight *serverFlight
}

func (c *endpointCache) getOrFetch(
	ctx context.Context,
	nowFn func() time.Time,
	ttl time.Duration,
	produce func(context.Context, time.Time) ([]byte, error),
) (cachedJSON, error) {
	now := nowFn()
	c.mu.Lock()
	if c.cached != nil && now.Before(c.cached.expiresAt) {
		entry := *c.cached
		c.mu.Unlock()
		return entry, nil
	}
	if fl := c.flight; fl != nil {
		c.mu.Unlock()
		select {
		case <-fl.done:
			return fl.entry, fl.err
		case <-ctx.Done():
			return cachedJSON{}, ctx.Err()
		}
	}
	fl := &serverFlight{done: make(chan struct{})}
	c.flight = fl
	c.mu.Unlock()

	go func() {
		var (
			body  []byte
			err   error
			entry cachedJSON
		)
		defer func() {
			if r := recover(); r != nil {
				err = fmt.Errorf("producer panic: %v", r)
			}
			c.mu.Lock()
			if err == nil {
				entry = cachedJSON{
					body:      body,
					etag:      computeETag(body),
					expiresAt: nowFn().Add(ttl),
				}
				ec := entry
				c.cached = &ec
			}
			fl.entry = entry
			fl.err = err
			if c.flight == fl {
				c.flight = nil
			}
			close(fl.done)
			c.mu.Unlock()
		}()
		flightCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), producerFlightCapTTL)
		defer cancel()
		body, err = produce(flightCtx, now)
	}()

	select {
	case <-fl.done:
		return fl.entry, fl.err
	case <-ctx.Done():
		return cachedJSON{}, ctx.Err()
	}
}

// HostServer serves TTL-cached abacus.quota.v1 and abacus.spend.v1 JSON over HTTP.
type HostServer struct {
	cfg HostServerConfig

	quotaCache   endpointCache
	spendCache   endpointCache
	tasksCache   endpointCache
	cardsCache   endpointCache
	factoryCache endpointCache
}

// NewHostServer creates a HostServer with sane defaults.
func NewHostServer(cfg HostServerConfig) *HostServer {
	if cfg.Host == "" {
		cfg.Host, _ = os.Hostname()
	}
	if cfg.ListenAddr == "" {
		cfg.ListenAddr = "127.0.0.1:8443"
	}
	if cfg.DefaultTTL <= 0 {
		cfg.DefaultTTL = defaultServerTTL
	}
	return &HostServer{cfg: cfg}
}

func (s *HostServer) now() time.Time {
	if s.cfg.Now != nil {
		return s.cfg.Now()
	}
	return time.Now()
}

// Handler returns the HTTP handler for /, /healthz, /pair, /quota, /spend, /tasks, /cards, /factory (and /v1/* aliases).
func (s *HostServer) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/", s.handleWebIndex)
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		writeJSONBytes(w, http.StatusOK, []byte(`{"ok":true}`), 0)
	})
	mux.HandleFunc("/pair", s.handlePair)
	mux.HandleFunc("/v1/pair", s.handlePair)
	mux.HandleFunc("/quota", s.handleQuota)
	mux.HandleFunc("/v1/quota", s.handleQuota)
	mux.HandleFunc("/spend", s.handleSpend)
	mux.HandleFunc("/v1/spend", s.handleSpend)
	mux.HandleFunc("/tasks", s.handleTasks)
	mux.HandleFunc("/v1/tasks", s.handleTasks)
	mux.HandleFunc("/cards", s.handleCards)
	mux.HandleFunc("/v1/cards", s.handleCards)
	mux.HandleFunc("/factory", s.handleFactory)
	mux.HandleFunc("/v1/factory", s.handleFactory)
	return mux
}

// Start binds ListenAddr, serves HTTP until ctx is canceled or shutdown is called,
// and returns the bound address and graceful shutdown function.
func (s *HostServer) Start(ctx context.Context) (string, func(context.Context) error, error) {
	ln, err := net.Listen("tcp", s.cfg.ListenAddr)
	if err != nil {
		return "", nil, fmt.Errorf("listen %s: %w", s.cfg.ListenAddr, err)
	}
	srv := &http.Server{
		Handler:           s.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
	}
	errCh := make(chan error, 1)
	go func() {
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
		close(errCh)
	}()

	go func() {
		<-ctx.Done()
		shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutCtx)
	}()

	return ln.Addr().String(), srv.Shutdown, nil
}

func (s *HostServer) authorize(r *http.Request) bool {
	if s.cfg.BearerToken == "" {
		return true
	}
	const prefix = "Bearer "
	auth := r.Header.Get("Authorization")
	if len(auth) <= len(prefix) || auth[:len(prefix)] != prefix {
		return false
	}
	got := auth[len(prefix):]
	return subtle.ConstantTimeCompare([]byte(got), []byte(s.cfg.BearerToken)) == 1
}

func (s *HostServer) handleQuota(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if !s.authorize(r) {
		writeJSONError(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	entry, err := s.cachedQuota(r.Context())
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSONCached(w, r, entry, s.ttlSeconds())
}

func (s *HostServer) handleSpend(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if !s.authorize(r) {
		writeJSONError(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	entry, err := s.cachedSpend(r.Context())
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSONCached(w, r, entry, s.ttlSeconds())
}

func (s *HostServer) handleTasks(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if !s.authorize(r) {
		writeJSONError(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	entry, err := s.cachedTasks(r.Context())
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSONCached(w, r, entry, s.ttlSeconds())
}

func (s *HostServer) handleCards(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if !s.authorize(r) {
		writeJSONError(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	entry, err := s.cachedCards(r.Context())
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSONCached(w, r, entry, s.ttlSeconds())
}

func (s *HostServer) handleFactory(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if !s.authorize(r) {
		writeJSONError(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	entry, err := s.cachedFactory(r.Context())
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSONCached(w, r, entry, s.ttlSeconds())
}

func (s *HostServer) handlePair(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	body, err := json.Marshal(PairInfo{
		Host:         s.cfg.Host,
		AuthRequired: s.cfg.BearerToken != "",
		TTLSeconds:   s.ttlSeconds(),
		Endpoints:    []string{"/healthz", "/pair", "/quota", "/spend", "/tasks", "/cards", "/factory"},
	})
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSONBytes(w, http.StatusOK, body, 0)
}

func (s *HostServer) ttlSeconds() int {
	return int(s.cfg.DefaultTTL.Seconds())
}

func computeETag(body []byte) string {
	sum := sha256.Sum256(body)
	return `"` + hex.EncodeToString(sum[:8]) + `"`
}

func (s *HostServer) cachedQuota(ctx context.Context) (cachedJSON, error) {
	ttlSecs := s.ttlSeconds()
	return s.quotaCache.getOrFetch(ctx, s.now, s.cfg.DefaultTTL, func(pctx context.Context, now time.Time) ([]byte, error) {
		var payload QuotaPayload
		var err error
		if s.cfg.QuotaProducer != nil {
			payload, err = s.cfg.QuotaProducer(pctx)
			if err != nil {
				return nil, err
			}
		} else {
			payload = QuotaPayload{
				Schema:      SchemaQuotaV1,
				Host:        s.cfg.Host,
				CollectedAt: now.UTC().Format(time.RFC3339),
				TTLSeconds:  &ttlSecs,
				Entries:     []QuotaEntry{},
			}
		}
		if payload.Schema == "" {
			payload.Schema = SchemaQuotaV1
		}
		if payload.CollectedAt == "" {
			payload.CollectedAt = now.UTC().Format(time.RFC3339)
		}
		if payload.Entries == nil {
			payload.Entries = []QuotaEntry{}
		}
		if err := payload.Validate(); err != nil {
			return nil, err
		}
		return json.Marshal(payload)
	})
}

func (s *HostServer) cachedSpend(ctx context.Context) (cachedJSON, error) {
	ttlSecs := s.ttlSeconds()
	return s.spendCache.getOrFetch(ctx, s.now, s.cfg.DefaultTTL, func(pctx context.Context, now time.Time) ([]byte, error) {
		var payload SpendPayload
		var err error
		if s.cfg.SpendProducer != nil {
			payload, err = s.cfg.SpendProducer(pctx)
			if err != nil {
				return nil, err
			}
		} else {
			payload = SpendPayload{
				Schema:      SchemaSpendV1,
				Host:        s.cfg.Host,
				Currency:    "USD",
				CollectedAt: now.UTC().Format(time.RFC3339),
				TTLSeconds:  &ttlSecs,
				Entries:     []SpendEntry{},
			}
		}
		if payload.Schema == "" {
			payload.Schema = SchemaSpendV1
		}
		if payload.CollectedAt == "" {
			payload.CollectedAt = now.UTC().Format(time.RFC3339)
		}
		if payload.Entries == nil {
			payload.Entries = []SpendEntry{}
		}
		if err := payload.Validate(); err != nil {
			return nil, err
		}
		return json.Marshal(payload)
	})
}

func (s *HostServer) cachedTasks(ctx context.Context) (cachedJSON, error) {
	ttlSecs := s.ttlSeconds()
	return s.tasksCache.getOrFetch(ctx, s.now, s.cfg.DefaultTTL, func(pctx context.Context, now time.Time) ([]byte, error) {
		var payload TasksPayload
		var err error
		if s.cfg.TasksProducer != nil {
			payload, err = s.cfg.TasksProducer(pctx)
			if err != nil {
				return nil, err
			}
		} else {
			payload = TasksPayload{
				Schema:      SchemaTasksV1,
				Host:        s.cfg.Host,
				CollectedAt: now.UTC().Format(time.RFC3339),
				TTLSeconds:  &ttlSecs,
				Entries:     []TaskEntry{},
			}
		}
		if payload.Schema == "" {
			payload.Schema = SchemaTasksV1
		}
		if payload.CollectedAt == "" {
			payload.CollectedAt = now.UTC().Format(time.RFC3339)
		}
		if payload.Entries == nil {
			payload.Entries = []TaskEntry{}
		}
		if err := payload.Validate(); err != nil {
			return nil, err
		}
		return json.Marshal(payload)
	})
}

func (s *HostServer) cachedCards(ctx context.Context) (cachedJSON, error) {
	ttlSecs := s.ttlSeconds()
	return s.cardsCache.getOrFetch(ctx, s.now, s.cfg.DefaultTTL, func(pctx context.Context, now time.Time) ([]byte, error) {
		if s.cfg.CardsDeckProducer != nil {
			cards, err := s.cfg.CardsDeckProducer(pctx)
			if err != nil {
				return nil, err
			}
			if cards == nil {
				cards = []CardPayload{}
			}
			for i := range cards {
				if cards[i].Schema == "" {
					cards[i].Schema = SchemaCardV1
				}
				if cards[i].CollectedAt == "" {
					cards[i].CollectedAt = now.UTC().Format(time.RFC3339)
				}
				if err := cards[i].Validate(); err != nil {
					return nil, fmt.Errorf("cards[%d]: %w", i, err)
				}
			}
			return json.Marshal(cards)
		}

		var payload CardPayload
		var err error
		if s.cfg.CardsProducer != nil {
			payload, err = s.cfg.CardsProducer(pctx)
			if err != nil {
				return nil, err
			}
		} else {
			payload = CardPayload{
				Schema:      SchemaCardV1,
				ID:          "host-status",
				Title:       s.cfg.Host,
				Host:        s.cfg.Host,
				CollectedAt: now.UTC().Format(time.RFC3339),
				TTLSeconds:  &ttlSecs,
				Blocks: []CardBlock{
					{Type: BlockBadge, Label: "status", Value: "online"},
				},
			}
		}
		if payload.Schema == "" {
			payload.Schema = SchemaCardV1
		}
		if payload.CollectedAt == "" {
			payload.CollectedAt = now.UTC().Format(time.RFC3339)
		}
		if err := payload.Validate(); err != nil {
			return nil, err
		}
		return json.Marshal(payload)
	})
}

func (s *HostServer) cachedFactory(ctx context.Context) (cachedJSON, error) {
	return s.factoryCache.getOrFetch(ctx, s.now, s.cfg.DefaultTTL, func(pctx context.Context, now time.Time) ([]byte, error) {
		var snap core.FactorySnapshot
		var err error
		if s.cfg.FactoryProducer != nil {
			snap, err = s.cfg.FactoryProducer(pctx)
			if err != nil {
				return nil, err
			}
		}
		if snap.CollectedAt == "" {
			snap.CollectedAt = now.UTC().Format(time.RFC3339)
		}
		if snap.Attention == nil {
			snap.Attention = []core.FactoryAttentionItem{}
		}
		if snap.Lanes == nil {
			snap.Lanes = []core.FactoryHostLane{}
		}
		if snap.Events == nil {
			snap.Events = []core.FactoryEvent{}
		}
		return json.Marshal(snap)
	})
}

func ifNoneMatchMatches(header, etag string) bool {
	if header == "" || etag == "" {
		return false
	}
	for _, part := range strings.Split(header, ",") {
		tag := strings.TrimSpace(part)
		if tag == "*" || tag == etag {
			return true
		}
	}
	return false
}

func writeJSONCached(w http.ResponseWriter, r *http.Request, c cachedJSON, ttlSecs int) {
	if c.etag != "" {
		w.Header().Set("ETag", c.etag)
		if ifNoneMatchMatches(r.Header.Get("If-None-Match"), c.etag) {
			w.Header().Set("X-Content-Type-Options", "nosniff")
			if ttlSecs > 0 {
				w.Header().Set("Cache-Control", fmt.Sprintf("max-age=%d", ttlSecs))
			}
			w.WriteHeader(http.StatusNotModified)
			return
		}
	}
	writeJSONBytes(w, http.StatusOK, c.body, ttlSecs)
}

func writeJSONBytes(w http.ResponseWriter, status int, body []byte, ttlSecs int) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if ttlSecs > 0 {
		w.Header().Set("Cache-Control", fmt.Sprintf("max-age=%d", ttlSecs))
	} else {
		w.Header().Set("Cache-Control", "no-store")
	}
	w.WriteHeader(status)
	_, _ = w.Write(body)
}

func writeJSONError(w http.ResponseWriter, status int, msg string) {
	b, _ := json.Marshal(struct {
		Error string `json:"error"`
	}{Error: msg})
	writeJSONBytes(w, status, b, 0)
}
