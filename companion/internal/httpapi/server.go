package httpapi

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"soju-evenhub/internal/ircclient"
	"soju-evenhub/internal/notify"
	"soju-evenhub/internal/store"
	"soju-evenhub/internal/stt"
	"soju-evenhub/internal/widget"
)

const ircCallTimeout = 12 * time.Second

type cachedWidget struct {
	payload widget.Payload
	expires time.Time
}

type server struct {
	st             *store.Store
	irc            ircclient.Client
	tr             stt.Transcriber
	allowedOrigins string
	mu             sync.Mutex
	widgetCache    map[string]cachedWidget
	notifyMu       sync.Mutex
	notifyLocks    map[string]*sync.Mutex
}

// NewServer constructs the companion HTTP API handler with CORS, health check, pairing, widget, notify, and STT routes.
func NewServer(st *store.Store, irc ircclient.Client, tr stt.Transcriber, allowedOrigins string) http.Handler {
	s := &server{
		st:             st,
		irc:            irc,
		tr:             tr,
		allowedOrigins: allowedOrigins,
		widgetCache:    map[string]cachedWidget{},
		notifyLocks:    map[string]*sync.Mutex{},
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	})
	mux.HandleFunc("POST /api/pair", s.handlePair)
	mux.HandleFunc("GET /api/widget", s.handleWidget)
	mux.HandleFunc("POST /api/notify", s.handleNotify)
	mux.HandleFunc("POST /api/stt", s.handleSTT)
	return s.corsMiddleware(mux)
}

func (s *server) corsMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := s.allowedOrigins
		if origin == "" {
			origin = "*"
		}
		w.Header().Set("Access-Control-Allow-Origin", origin)
		w.Header().Set("Access-Control-Allow-Headers", "Authorization, Content-Type, X-EvenHub-Recipient-Id, X-EvenHub-Plugin-Version")
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func randomToken() string {
	b := make([]byte, 24)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func (s *server) resolvePairing(r *http.Request) (*store.Pairing, error) {
	if auth := r.Header.Get("Authorization"); strings.HasPrefix(auth, "Bearer ") {
		return s.st.GetByToken(strings.TrimPrefix(auth, "Bearer "))
	}
	if tok := r.URL.Query().Get("token"); tok != "" {
		return s.st.GetByToken(tok)
	}
	if recip := r.Header.Get("X-EvenHub-Recipient-Id"); recip != "" {
		return s.st.GetByRecipientID(recip)
	}
	return nil, store.ErrNotFound
}

func (s *server) handlePair(w http.ResponseWriter, r *http.Request) {
	var req struct {
		PairToken      string   `json:"pairToken"`
		RecipientID    string   `json:"recipientId"`
		SojuWsURL      string   `json:"sojuWsUrl"`
		Username       string   `json:"username"`
		Password       string   `json:"password"`
		Nick           string   `json:"nick"`
		PinnedChannels []string `json:"pinnedChannels"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json"})
		return
	}
	if req.SojuWsURL == "" || req.Username == "" || req.Password == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "sojuWsUrl, username, and password are required"})
		return
	}
	if req.Nick == "" {
		req.Nick = req.Username
	}
	ircCtx, cancel := context.WithTimeout(r.Context(), ircCallTimeout)
	defer cancel()
	if err := s.irc.VerifyLogin(ircCtx, req.SojuWsURL, req.Username, req.Password, req.Nick); err != nil {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": err.Error()})
		return
	}
	token := req.PairToken
	if token == "" {
		token = randomToken()
	}
	p := store.Pairing{
		PairToken:      token,
		RecipientID:    req.RecipientID,
		SojuWsURL:      req.SojuWsURL,
		Username:       req.Username,
		Password:       req.Password,
		Nick:           req.Nick,
		PinnedChannels: req.PinnedChannels,
		LastNotifiedAt: time.Now().UTC().Add(-5 * time.Minute),
	}
	if err := s.st.UpsertPairing(p); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	s.mu.Lock()
	delete(s.widgetCache, token)
	s.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]string{"pairToken": token})
}

func (s *server) handleWidget(w http.ResponseWriter, r *http.Request) {
	p, err := s.resolvePairing(r)
	if err != nil {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unpaired"})
		return
	}
	s.mu.Lock()
	if c, ok := s.widgetCache[p.PairToken]; ok && time.Now().Before(c.expires) {
		s.mu.Unlock()
		writeJSON(w, http.StatusOK, c.payload)
		return
	}
	s.mu.Unlock()

	ircCtx, cancel := context.WithTimeout(r.Context(), ircCallTimeout)
	defer cancel()
	snap, err := s.irc.FetchSnapshot(ircCtx, p.SojuWsURL, p.Username, p.Password, p.Nick, p.PinnedChannels, time.Time{})
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	payload := widget.Build(snap)
	s.mu.Lock()
	s.widgetCache[p.PairToken] = cachedWidget{payload: payload, expires: time.Now().Add(30 * time.Second)}
	s.mu.Unlock()
	writeJSON(w, http.StatusOK, payload)
}

func (s *server) lockNotifyToken(token string) func() {
	s.notifyMu.Lock()
	mu, ok := s.notifyLocks[token]
	if !ok {
		mu = &sync.Mutex{}
		s.notifyLocks[token] = mu
	}
	s.notifyMu.Unlock()
	mu.Lock()
	return mu.Unlock
}

func (s *server) handleNotify(w http.ResponseWriter, r *http.Request) {
	p, err := s.resolvePairing(r)
	if err != nil {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unpaired"})
		return
	}
	unlock := s.lockNotifyToken(p.PairToken)
	defer unlock()

	// Re-read under the per-token lock so concurrent polls observe the latest cursor and seen IDs.
	p, err = s.st.GetByToken(p.PairToken)
	if err != nil {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unpaired"})
		return
	}

	ircCtx, cancel := context.WithTimeout(r.Context(), ircCallTimeout)
	defer cancel()
	snap, err := s.irc.FetchSnapshot(ircCtx, p.SojuWsURL, p.Username, p.Password, p.Nick, p.PinnedChannels, p.LastNotifiedAt)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	items, seen, latest := notify.Detect(p.Nick, snap.Messages, p.NotifiedMsgIDs)
	if items == nil {
		items = []notify.Item{}
	}
	if !latest.IsZero() {
		if err := s.st.UpdateNotifyCursor(p.PairToken, latest, seen); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"notifications": items})
}

func (s *server) handleSTT(w http.ResponseWriter, r *http.Request) {
	if _, err := s.resolvePairing(r); err != nil {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
		return
	}
	audio, err := io.ReadAll(io.LimitReader(r.Body, stt.MaxAudioBytes+1))
	if err != nil || len(audio) > stt.MaxAudioBytes {
		writeJSON(w, http.StatusRequestEntityTooLarge, map[string]string{"error": "audio too large"})
		return
	}
	text, err := s.tr.Transcribe(r.Context(), audio, r.Header.Get("Content-Type"))
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"text": text})
}
