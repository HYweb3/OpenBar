package main

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"candle/lang"
	"candle/market"
)

// One-Click OHLCV CSV Export and Opt-In Loopback-Only Local AI / Agent HTTP
// JSON Control & Snapshot Bridge (127.0.0.1:19836).

const defaultLocalAPIPort = 19836

var (
	csvIcon = svg("<path d='M3 2.5h7l3 3v8a1 1 0 0 1-1 1H3a1 1 0 0 1-1-1v-10a1 1 0 0 1 1-1z'/><path d='M10 2.5v3h3M5 9h6M5 11.5h4'/>")
	apiIcon = svg("<path d='M5 4.5 2 8l3 3.5M11 4.5 14 8l-3 3.5M9.2 3.5l-2.4 9'/>")
)

func localAPIPort(p int) int {
	if p < 1 || p > 65535 {
		return defaultLocalAPIPort
	}
	return p
}

// formatBarsCSV serializes OHLCV bars as RFC3339-timestamped CSV bytes in loc
// (defaulting to UTC when loc is nil).
func formatBarsCSV(bars []market.Bar, loc *time.Location) []byte {
	if loc == nil {
		loc = time.UTC
	}
	var buf bytes.Buffer
	buf.Grow(len(bars)*64 + 64)
	buf.WriteString("time,timestamp_ms,open,high,low,close,volume\n")
	for _, b := range bars {
		buf.WriteString(time.UnixMilli(b.T).In(loc).Format(time.RFC3339))
		buf.WriteByte(',')
		buf.WriteString(strconv.FormatInt(b.T, 10))
		buf.WriteByte(',')
		buf.WriteString(strconv.FormatFloat(b.O, 'f', -1, 64))
		buf.WriteByte(',')
		buf.WriteString(strconv.FormatFloat(b.H, 'f', -1, 64))
		buf.WriteByte(',')
		buf.WriteString(strconv.FormatFloat(b.L, 'f', -1, 64))
		buf.WriteByte(',')
		buf.WriteString(strconv.FormatFloat(b.C, 'f', -1, 64))
		buf.WriteByte(',')
		buf.WriteString(strconv.FormatFloat(b.V, 'f', -1, 64))
		buf.WriteByte('\n')
	}
	return buf.Bytes()
}

// exportCSV formats the active chart's loaded bars and saves them via saveCSV.
func (a *application) exportCSV() {
	cl := a.activeCell()
	if len(cl.bars) == 0 {
		a.notify(lang.T("没有可导出的 K 线数据"), "")
		return
	}
	loc := a.set.Chart.loc()
	data := formatBarsCSV(cl.bars, loc)
	sym := strings.NewReplacer(":", "-", "/", "-").Replace(cl.symbol)
	name := sym + "-" + cl.interval + "-" + time.Now().In(loc).Format("20060102-150405") + ".csv"
	switch path, err := a.saveCSV(name, data); {
	case err != nil:
		a.notify(lang.F("CSV 没导出上：%s", err), "")
	case path != "":
		a.notify(lang.F("已导出 CSV：%s", path), "")
	}
}

type localAPIServer struct {
	srv        *http.Server
	ln         net.Listener
	addr       string
	baseCtx    context.Context
	cancelBase context.CancelFunc
	done       chan struct{}
	once       sync.Once
}

func (s *localAPIServer) close() {
	s.once.Do(func() {
		// Cancel all in-flight request contexts first so any callMain waiting on
		// the main thread unblocks immediately without deadlocking shutdown.
		s.cancelBase()
		_ = s.srv.Close()
		<-s.done
	})
}

// callMain marshals fn onto the application's main thread via a.post and waits
// for completion or ctx cancellation.
func (a *application) callMain(ctx context.Context, fn func()) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	done := make(chan struct{}, 1)
	a.post(func() {
		if ctx.Err() != nil {
			return
		}
		defer func() { done <- struct{}{} }()
		fn()
	})
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// startLocalAPIOn binds a loopback-only HTTP server on addr (host must be
// "127.0.0.1"; port may be "0" for ephemeral test listeners).
func (a *application) startLocalAPIOn(addr string) error {
	host, _, err := net.SplitHostPort(addr)
	if err != nil || host != "127.0.0.1" {
		err = fmt.Errorf("local API must bind 127.0.0.1 only, got %q", addr)
		a.apiErr = err.Error()
		return err
	}
	a.stopLocalAPI()
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		a.apiErr = err.Error()
		return err
	}
	baseCtx, cancel := context.WithCancel(context.Background())
	mux := http.NewServeMux()
	mux.HandleFunc("/api/state", a.handleAPIState)
	mux.HandleFunc("/api/bars", a.handleAPIBars)
	mux.HandleFunc("/api/history", a.handleAPIHistory)
	mux.HandleFunc("/api/export.csv", a.handleAPIExportCSV)
	mux.HandleFunc("/api/snapshot.png", a.handleAPISnapshot)
	mux.HandleFunc("/api/chart", a.handleAPIChart)
	mux.HandleFunc("/api/alert", a.handleAPIAlert)
	mux.HandleFunc("/api/drawing", a.handleAPIDrawing)
	mux.HandleFunc("/api/drawing/tools", a.handleAPIDrawingTools)
	mux.HandleFunc("/api/drawing/defaults", a.handleAPIDrawingDefaults)
	mux.HandleFunc("/api/drawing/measure", a.handleAPIDrawingMeasure)
	mux.HandleFunc("/api/drawing/{operation}", a.handleAPIDrawingOperation)
	mux.HandleFunc("/api/notes", a.handleAPINotes)
	mux.HandleFunc("/api/tools", a.handleAPITools)
	mux.HandleFunc("/api/tools/", a.handleAPITools)
	mux.HandleFunc("/api/pine", a.handleAPIPine)
	mux.HandleFunc("/mcp", a.handleMCP)
	s := &localAPIServer{
		srv: &http.Server{
			Handler:           localAPIGuard(mux),
			BaseContext:       func(net.Listener) context.Context { return baseCtx },
			ReadHeaderTimeout: 5 * time.Second,
			ReadTimeout:       15 * time.Second,
			WriteTimeout:      30 * time.Second,
		},
		ln:         ln,
		addr:       ln.Addr().String(),
		baseCtx:    baseCtx,
		cancelBase: cancel,
		done:       make(chan struct{}),
	}
	a.api, a.apiAddr, a.apiErr = s, s.addr, ""
	go func() {
		defer close(s.done)
		_ = s.srv.Serve(ln)
	}()
	return nil
}

func (a *application) stopLocalAPI() {
	s := a.api
	a.api, a.apiAddr = nil, ""
	if s != nil {
		s.close()
	}
}

// syncLocalAPI reconciles the running loopback HTTP server with settings.
func (a *application) syncLocalAPI() {
	if !a.set.LocalAPI {
		a.stopLocalAPI()
		a.apiErr = ""
		return
	}
	if a.ensureLocalAPIKey() {
		a.save()
	}
	want := "127.0.0.1:" + strconv.Itoa(localAPIPort(a.set.LocalAPIPort))
	if a.api != nil && a.apiAddr == want {
		return
	}
	_ = a.startLocalAPIOn(want)
}

func writeAPIJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeAPIError(w http.ResponseWriter, status int, msg string) {
	writeAPIJSON(w, status, map[string]string{"error": msg})
}

// localAPIGuard rejects browser cross-origin requests (any Origin header) and
// non-loopback Host headers (DNS rebinding protection) before hitting handlers.
func localAPIGuard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Origin") != "" {
			writeAPIError(w, http.StatusForbidden, "cross-origin requests are not allowed")
			return
		}
		// A page's <img> or no-cors fetch has no Origin, but says where it is from.
		switch r.Header.Get("Sec-Fetch-Site") {
		case "", "none", "same-origin":
		default:
			writeAPIError(w, http.StatusForbidden, "cross-origin requests are not allowed")
			return
		}
		if r.Host != "" {
			host := r.Host
			if h, _, err := net.SplitHostPort(r.Host); err == nil {
				host = h
			}
			switch strings.ToLower(host) {
			case "127.0.0.1", "localhost", "::1":
			default:
				writeAPIError(w, http.StatusForbidden, "non-loopback Host header is not allowed")
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func decodeAPIJSON(w http.ResponseWriter, r *http.Request, dst any) bool {
	defer r.Body.Close()
	if ct := r.Header.Get("Content-Type"); ct != "" {
		mediaType, _, err := mime.ParseMediaType(ct)
		if err != nil || mediaType != "application/json" {
			writeAPIError(w, http.StatusUnsupportedMediaType, "Content-Type must be application/json")
			return false
		}
	} else {
		writeAPIError(w, http.StatusUnsupportedMediaType, "Content-Type must be application/json")
		return false
	}
	body := http.MaxBytesReader(w, r.Body, 1<<20)
	dec := json.NewDecoder(body)
	if err := dec.Decode(dst); err != nil {
		status := http.StatusBadRequest
		if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
			status = http.StatusRequestEntityTooLarge
		}
		writeAPIError(w, status, "invalid JSON: "+err.Error())
		return false
	}
	if err := dec.Decode(new(json.RawMessage)); err != io.EOF {
		status := http.StatusBadRequest
		if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
			status = http.StatusRequestEntityTooLarge
		}
		writeAPIError(w, status, "request must contain one JSON value")
		return false
	}
	return true
}

func (a *application) handleAPIState(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeAPIError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	resp, err := a.apiState(r.Context())
	if err != nil {
		writeAPIError(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	writeAPIJSON(w, http.StatusOK, resp)
}

// apiState is the active chart's state, as GET /api/state and MCP's
// chart_state answer.
type apiState struct {
	Symbol        string   `json:"symbol"`
	Interval      string   `json:"interval"`
	ChartType     string   `json:"chartType"`
	Scale         string   `json:"scale"`
	LastPrice     float64  `json:"lastPrice"`
	BarCount      int      `json:"barCount"`
	ReplayActive  bool     `json:"replayActive"`
	Watchlist     []string `json:"watchlist"`
	Indicators    []string `json:"indicators"`
	Compares      []string `json:"compares"`
	AlertsCount   int      `json:"alertsCount"`
	DrawingsCount int      `json:"drawingsCount"`
	NotesCount    int      `json:"notesCount"`
}

func (a *application) apiState(ctx context.Context) (apiState, error) {
	var resp apiState
	err := a.callMain(ctx, func() {
		cl := a.activeCell()
		a.on(cl, func() {
			last, _, _, ok, _ := a.lastPrice()
			if !ok {
				last = 0
			}
			watch := slices.Clone(a.watchedSymbols())
			if watch == nil {
				watch = []string{}
			}
			inds := make([]string, 0, len(cl.indicators))
			for _, ind := range cl.indicators {
				inds = append(inds, ind.Kind)
			}
			cmps := make([]string, 0, len(cl.compares))
			for _, cs := range cl.compares {
				cmps = append(cmps, cs.Symbol)
			}
			resp = apiState{
				Symbol:        cl.symbol,
				Interval:      cl.interval,
				ChartType:     cmp.Or(a.set.Chart.Type, "candles"),
				Scale:         cmp.Or(a.set.Chart.Scale, "regular"),
				LastPrice:     last,
				BarCount:      len(cl.bars),
				ReplayActive:  cl.replay.active,
				Watchlist:     watch,
				Indicators:    inds,
				Compares:      cmps,
				AlertsCount:   a.activeAlertCount(),
				DrawingsCount: len(a.set.Drawings[cl.symbol]),
				NotesCount:    len(a.set.Notes[cl.symbol]),
			}
		})
	})
	return resp, err
}

func (a *application) handleAPIBars(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeAPIError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	limit := 200
	if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil {
			writeAPIError(w, http.StatusBadRequest, "invalid limit")
			return
		}
		limit = min(max(n, 1), 5000)
	}
	resp, err := a.apiBars(r.Context(), limit)
	if err != nil {
		writeAPIError(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	writeAPIJSON(w, http.StatusOK, resp)
}

type apiBar struct {
	T int64   `json:"t"`
	O float64 `json:"o"`
	H float64 `json:"h"`
	L float64 `json:"l"`
	C float64 `json:"c"`
	V float64 `json:"v"`
}

// apiBars are the active chart's newest limit bars, as GET /api/bars and
// MCP's chart_bars answer.
type apiBars struct {
	Symbol   string   `json:"symbol"`
	Interval string   `json:"interval"`
	Count    int      `json:"count"`
	Bars     []apiBar `json:"bars"`
}

func (a *application) apiBars(ctx context.Context, limit int) (apiBars, error) {
	var resp apiBars
	err := a.callMain(ctx, func() {
		cl := a.activeCell()
		src := cl.bars
		if len(src) > limit {
			src = src[len(src)-limit:]
		}
		out := make([]apiBar, 0, len(src))
		for _, b := range src {
			out = append(out, apiBar{T: b.T, O: b.O, H: b.H, L: b.L, C: b.C, V: b.V})
		}
		resp = apiBars{
			Symbol:   cl.symbol,
			Interval: cl.interval,
			Count:    len(out),
			Bars:     out,
		}
	})
	return resp, err
}

func (a *application) handleAPIExportCSV(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeAPIError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	out, err := a.apiExportChart(r.Context())
	if err != nil {
		writeAPIError(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, out.Filename))
	w.WriteHeader(http.StatusOK)
	_, _ = io.WriteString(w, out.Data)
}

func (a *application) handleAPISnapshot(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeAPIError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	out, err := a.apiSnapshot(r.Context())
	if err != nil {
		writeAPIError(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	w.Header().Set("Content-Type", out.MimeType)
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(out.Data)
}

func (a *application) handleAPIChart(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeAPIError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var req apiChartRequest
	if !decodeAPIJSON(w, r, &req) {
		return
	}
	out, err := a.apiUpdateChart(r.Context(), req)
	if err != nil {
		writeAPIMutationError(w, err)
		return
	}
	writeAPIJSON(w, http.StatusOK, out)
}

func (a *application) handleAPIAlert(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeAPIError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var req apiAlertRequest
	if !decodeAPIJSON(w, r, &req) {
		return
	}
	out, err := a.apiCreateAlert(r.Context(), req)
	if err != nil {
		writeAPIMutationError(w, err)
		return
	}
	writeAPIJSON(w, http.StatusOK, out)
}

type apiNote struct {
	chartNote
	Symbol string `json:"symbol,omitempty"`
}

func (a *application) handleAPINotes(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		out, err := a.apiListNotes(r.Context(), r.URL.Query().Get("symbol"))
		if err != nil {
			writeAPIError(w, http.StatusServiceUnavailable, err.Error())
			return
		}
		writeAPIJSON(w, http.StatusOK, out)
	case http.MethodPost:
		var req apiNoteRequest
		if !decodeAPIJSON(w, r, &req) {
			return
		}
		out, err := a.apiCreateNote(r.Context(), req)
		if err != nil {
			writeAPIMutationError(w, err)
			return
		}
		writeAPIJSON(w, http.StatusOK, out)
	default:
		writeAPIError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

// validatePortInput validates a user-typed TCP port string: empty selects
// defaultLocalAPIPort; otherwise requires an integer in [1024, 65535].
func validatePortInput(s string) (int, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return defaultLocalAPIPort, true
	}
	n, err := strconv.Atoi(s)
	if err != nil || n < 1024 || n > 65535 {
		return 0, false
	}
	return n, true
}
