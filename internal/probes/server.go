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
)

const defaultServerTTL = 60 * time.Second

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
}

type cachedJSON struct {
	body      []byte
	etag      string
	expiresAt time.Time
}

// HostServer serves TTL-cached abacus.quota.v1 and abacus.spend.v1 JSON over HTTP.
type HostServer struct {
	cfg HostServerConfig

	mu         sync.Mutex
	quotaCache *cachedJSON
	spendCache *cachedJSON
	tasksCache *cachedJSON
	cardsCache *cachedJSON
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

// Handler returns the HTTP handler for /healthz, /quota, /v1/quota, /spend, and /v1/spend.
func (s *HostServer) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		writeJSONBytes(w, http.StatusOK, []byte(`{"ok":true}`), 0)
	})
	mux.HandleFunc("/quota", s.handleQuota)
	mux.HandleFunc("/v1/quota", s.handleQuota)
	mux.HandleFunc("/spend", s.handleSpend)
	mux.HandleFunc("/v1/spend", s.handleSpend)
	mux.HandleFunc("/tasks", s.handleTasks)
	mux.HandleFunc("/v1/tasks", s.handleTasks)
	mux.HandleFunc("/cards", s.handleCards)
	mux.HandleFunc("/v1/cards", s.handleCards)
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

func (s *HostServer) ttlSeconds() int {
	return int(s.cfg.DefaultTTL.Seconds())
}

func computeETag(body []byte) string {
	sum := sha256.Sum256(body)
	return `"` + hex.EncodeToString(sum[:8]) + `"`
}

func (s *HostServer) cachedQuota(ctx context.Context) (cachedJSON, error) {
	now := s.now()
	ttlSecs := s.ttlSeconds()
	s.mu.Lock()
	if s.quotaCache != nil && now.Before(s.quotaCache.expiresAt) {
		c := *s.quotaCache
		s.mu.Unlock()
		return c, nil
	}
	s.mu.Unlock()

	var payload QuotaPayload
	var err error
	if s.cfg.QuotaProducer != nil {
		payload, err = s.cfg.QuotaProducer(ctx)
		if err != nil {
			return cachedJSON{}, err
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
		return cachedJSON{}, err
	}
	b, err := json.Marshal(payload)
	if err != nil {
		return cachedJSON{}, err
	}

	c := cachedJSON{body: b, etag: computeETag(b), expiresAt: now.Add(s.cfg.DefaultTTL)}
	s.mu.Lock()
	s.quotaCache = &c
	s.mu.Unlock()
	return c, nil
}

func (s *HostServer) cachedSpend(ctx context.Context) (cachedJSON, error) {
	now := s.now()
	ttlSecs := s.ttlSeconds()
	s.mu.Lock()
	if s.spendCache != nil && now.Before(s.spendCache.expiresAt) {
		c := *s.spendCache
		s.mu.Unlock()
		return c, nil
	}
	s.mu.Unlock()

	var payload SpendPayload
	var err error
	if s.cfg.SpendProducer != nil {
		payload, err = s.cfg.SpendProducer(ctx)
		if err != nil {
			return cachedJSON{}, err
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
		return cachedJSON{}, err
	}
	b, err := json.Marshal(payload)
	if err != nil {
		return cachedJSON{}, err
	}

	c := cachedJSON{body: b, etag: computeETag(b), expiresAt: now.Add(s.cfg.DefaultTTL)}
	s.mu.Lock()
	s.spendCache = &c
	s.mu.Unlock()
	return c, nil
}

func (s *HostServer) cachedTasks(ctx context.Context) (cachedJSON, error) {
	now := s.now()
	ttlSecs := s.ttlSeconds()
	s.mu.Lock()
	if s.tasksCache != nil && now.Before(s.tasksCache.expiresAt) {
		c := *s.tasksCache
		s.mu.Unlock()
		return c, nil
	}
	s.mu.Unlock()

	var payload TasksPayload
	var err error
	if s.cfg.TasksProducer != nil {
		payload, err = s.cfg.TasksProducer(ctx)
		if err != nil {
			return cachedJSON{}, err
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
		return cachedJSON{}, err
	}
	b, err := json.Marshal(payload)
	if err != nil {
		return cachedJSON{}, err
	}

	c := cachedJSON{body: b, etag: computeETag(b), expiresAt: now.Add(s.cfg.DefaultTTL)}
	s.mu.Lock()
	s.tasksCache = &c
	s.mu.Unlock()
	return c, nil
}

func (s *HostServer) cachedCards(ctx context.Context) (cachedJSON, error) {
	now := s.now()
	ttlSecs := s.ttlSeconds()
	s.mu.Lock()
	if s.cardsCache != nil && now.Before(s.cardsCache.expiresAt) {
		c := *s.cardsCache
		s.mu.Unlock()
		return c, nil
	}
	s.mu.Unlock()

	var b []byte
	if s.cfg.CardsDeckProducer != nil {
		cards, err := s.cfg.CardsDeckProducer(ctx)
		if err != nil {
			return cachedJSON{}, err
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
				return cachedJSON{}, fmt.Errorf("cards[%d]: %w", i, err)
			}
		}
		b, err = json.Marshal(cards)
		if err != nil {
			return cachedJSON{}, err
		}
	} else {
		var payload CardPayload
		var err error
		if s.cfg.CardsProducer != nil {
			payload, err = s.cfg.CardsProducer(ctx)
			if err != nil {
				return cachedJSON{}, err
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
			return cachedJSON{}, err
		}
		b, err = json.Marshal(payload)
		if err != nil {
			return cachedJSON{}, err
		}
	}

	c := cachedJSON{body: b, etag: computeETag(b), expiresAt: now.Add(s.cfg.DefaultTTL)}
	s.mu.Lock()
	s.cardsCache = &c
	s.mu.Unlock()
	return c, nil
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
