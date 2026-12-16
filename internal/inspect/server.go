// Package inspect provides a lightweight HTTP+SSE server for monitoring aget
// sessions in real time. It reads session records and snapshots from disk and
// streams updates to connected clients. Zero dependencies beyond the stdlib.
package inspect

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/izzzzzi/agent-aget/internal/session"
	"github.com/izzzzzi/agent-aget/internal/snapshot"
	"github.com/izzzzzi/agent-aget/internal/state"
)

// Server is the inspect HTTP server.
type Server struct {
	port           int
	sessions       *session.Registry
	snapshots      *snapshot.Store
	html           string // embedded dashboard HTML
	streamInterval time.Duration
}

// New creates an inspect server that reads from the aget state directories.
func New(port int) *Server {
	return &Server{
		port:           port,
		sessions:       session.NewRegistry(state.SessionsDir()),
		snapshots:      snapshot.NewStore(state.SnapshotsDir()),
		html:           dashboardHTML,
		streamInterval: 2 * time.Second,
	}
}

// ListenAndServe starts the HTTP server on the configured port.
func (s *Server) ListenAndServe() error {
	return s.ListenAndServeContext(context.Background())
}

// ListenAndServeContext starts the HTTP server and shuts it down gracefully
// when ctx is cancelled.
func (s *Server) ListenAndServeContext(ctx context.Context) error {
	server := s.httpServer()
	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = server.Shutdown(shutdownCtx)
	}()
	log.Printf("inspect server listening on http://%s", server.Addr)
	err := server.ListenAndServe()
	if err == http.ErrServerClosed && ctx.Err() != nil {
		return nil
	}
	return err
}

func (s *Server) httpServer() *http.Server {
	mux := http.NewServeMux()
	mux.HandleFunc("/", s.handleIndex)
	mux.HandleFunc("/api/sessions", s.handleSessions)
	mux.HandleFunc("/api/snapshot/", s.handleSnapshot)
	mux.HandleFunc("/api/stream", s.handleStream)
	addr := fmt.Sprintf("127.0.0.1:%d", s.port)
	return &http.Server{Addr: addr, Handler: mux, ReadHeaderTimeout: 10 * time.Second}
}

func (s *Server) handleIndex(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write([]byte(s.html))
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

func (s *Server) handleSessions(w http.ResponseWriter, r *http.Request) {
	records, err := s.sessions.List()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, records)
}

func (s *Server) handleSnapshot(w http.ResponseWriter, r *http.Request) {
	sid := r.URL.Path[len("/api/snapshot/"):]
	if sid == "" {
		http.Error(w, "sid required", http.StatusBadRequest)
		return
	}
	rec, err := s.snapshots.Load(sid)
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	writeJSON(w, rec)
}

func (s *Server) handleStream(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming not supported", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")

	interval := s.streamInterval
	if interval <= 0 {
		interval = 2 * time.Second
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	// prevSig is the exact state signature of the last sent event; empty
	// means nothing sent yet, so the first tick always emits.
	prevSig := ""
	first := true

	send := func() {
		records, err := s.sessions.List()
		if err != nil {
			return
		}
		sig := sessionsSignature(records)
		if !first && sig == prevSig {
			return
		}
		first = false
		prevSig = sig

		data, _ := json.Marshal(map[string]any{
			"sessions": records,
			"time":     time.Now().UTC(),
		})
		fmt.Fprintf(w, "data: %s\n\n", data)
		flusher.Flush()
	}

	for {
		select {
		case <-r.Context().Done():
			return
		case <-ticker.C:
			send()
		}
	}
}

// sessionsSignature fingerprints the exact session state so any replacement
// or update — even one keeping the session count identical — is detected.
func sessionsSignature(records []session.Record) string {
	parts := make([]string, 0, len(records))
	for _, rec := range records {
		parts = append(parts, strings.Join([]string{
			rec.SID,
			fmt.Sprint(rec.UpdatedAt.UnixNano()),
			rec.URL,
			rec.TargetID,
			rec.FrameID,
		}, "|"))
	}
	return strings.Join(parts, ";")
}

// dashboardHTML is the embedded inspect dashboard.
const dashboardHTML = `<!DOCTYPE html>
<html lang="en">
<head><meta charset="utf-8"><title>aget inspect</title>
<style>
body{font-family:system-ui,sans-serif;margin:2rem;background:#1a1a2e;color:#eee;}
h1{color:#4fc3f7}
.sessions{display:grid;gap:1rem;grid-template-columns:repeat(auto-fill,minmax(320px,1fr))}
.card{background:#16213e;border-radius:8px;padding:1rem;border:1px solid #0f3460}
.card h3{margin:0 0 .5rem}
.card .url{color:#90caf9;font-size:.85rem;word-break:break-all}
.card .meta{color:#999;font-size:.8rem;margin-top:.5rem;white-space:pre-line}
.card .actions{display:flex;gap:.5rem;margin-top:.75rem}
.card .actions a{padding:.3rem .6rem;background:#0f3460;color:#4fc3f7;border-radius:4px;text-decoration:none;font-size:.8rem}
.card .actions a:hover{background:#1a5276}
.snap{background:#0d2137;border-radius:6px;padding:.75rem;margin-top:.75rem}
.snap pre{font-size:.75rem;max-height:200px;overflow:auto;color:#bbb}
#log{font-family:monospace;font-size:.75rem;background:#0d1117;padding:.5rem;border-radius:4px;max-height:120px;overflow:auto;margin-top:1rem}
#log div{margin:.1rem 0}
</style></head>
<body>
<h1>aget inspect</h1>
<p>Streaming session state from <code>AGET_STATE_DIR</code></p>
<div id="sessions" class="sessions"></div>
<div id="log"></div>
<script>
const es = new EventSource('/api/stream');
const sessionsDiv = document.getElementById('sessions');
const logDiv = document.getElementById('log');
function log(msg){const d=document.createElement('div');d.textContent=new Date().toLocaleTimeString()+' '+msg;logDiv.prepend(d);if(logDiv.children.length>50)logDiv.lastChild.remove()}
es.onmessage = (e) => {
  const data = JSON.parse(e.data);
  sessionsDiv.innerHTML = '';
  for (const s of data.sessions) {
    const card = document.createElement('div'); card.className = 'card';
    const url = s.url || 'no url';
    card.innerHTML = '<h3></h3><div class="url"></div><div class="meta"></div><div class="actions"><a class="snapshot-json">Snapshot JSON</a><a class="snapshot-view" href="#">View Snapshot</a></div><div class="snap" style="display:none"><pre>loading...</pre></div>';
    card.querySelector('h3').textContent = s.name || s.sid;
    card.querySelector('.url').textContent = url;
    card.querySelector('.meta').textContent = 'SID: ' + s.sid + '\nCreated: ' + new Date(s.created_at).toLocaleString();
    card.querySelector('.snapshot-json').href = '/api/snapshot/' + encodeURIComponent(s.sid);
    card.querySelector('.snapshot-view').addEventListener('click', (event) => {
      event.preventDefault();
      loadSnapshot(s.sid, card.querySelector('.snap'));
    });
    sessionsDiv.appendChild(card);
  }
  log('refreshed ' + data.sessions.length + ' sessions');
};
async function loadSnapshot(sid, snap) {
  snap.style.display = 'block';
  snap.querySelector('pre').textContent = 'loading...';
  try {
    const r = await fetch('/api/snapshot/'+encodeURIComponent(sid));
    const j = await r.json();
    snap.querySelector('pre').textContent = JSON.stringify(j, null, 2);
  } catch(e) { snap.querySelector('pre').textContent = 'error: '+e; }
}
</script>
</body></html>`
