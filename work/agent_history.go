package main

import (
	"cmp"
	"context"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"candle/market"
)

type apiHistoryRequest struct {
	Symbol   string `json:"symbol"`
	Interval string `json:"interval"`
	Start    int64  `json:"start"`
	End      int64  `json:"end"`
	Limit    int    `json:"limit"`
}

type apiHistoryResult struct {
	Symbol   string           `json:"symbol"`
	Interval string           `json:"interval"`
	Source   string           `json:"source"`
	End      int64            `json:"end"`
	Count    int              `json:"count"`
	Bars     []apiBar         `json:"bars"`
	NextEnd  *int64           `json:"nextEnd,omitempty"`
	Reason   string           `json:"reason"`
	Error    *apiHistoryError `json:"error,omitempty"`
}

type apiHistoryError struct {
	Code           string `json:"code"`
	Message        string `json:"message"`
	UpstreamStatus int    `json:"upstreamStatus,omitempty"`
	RetryAfterMs   int64  `json:"retryAfterMs,omitempty"`
}

func (e *apiHistoryError) Error() string { return e.Message }

func (e *apiHistoryError) Is(target error) bool {
	return e.Code == "context_canceled" && target == context.Canceled ||
		e.Code == "deadline_exceeded" && target == context.DeadlineExceeded
}

func historyError(err error) *apiHistoryError {
	var detail *apiHistoryError
	if errors.As(err, &detail) {
		return detail
	}
	detail = &apiHistoryError{Code: "upstream_error", Message: err.Error()}
	var requestErr *url.Error
	if errors.As(err, &requestErr) {
		detail.Message = strings.Replace(detail.Message, requestErr.Error(), requestErr.Op+": "+requestErr.Err.Error(), 1)
	}
	var status *market.StatusError
	if errors.As(err, &status) {
		detail.UpstreamStatus = status.Code
		detail.RetryAfterMs = status.RetryAfter.Milliseconds()
	}
	switch {
	case errors.Is(err, context.Canceled):
		detail.Code = "context_canceled"
	case errors.Is(err, context.DeadlineExceeded):
		detail.Code = "deadline_exceeded"
	}
	return detail
}

func (a *application) apiHistoryQuery(req apiHistoryRequest) apiHistoryResult {
	cl := a.activeCell()
	sym := cmp.Or(strings.TrimSpace(req.Symbol), cl.symbol)
	iv := cmp.Or(strings.TrimSpace(req.Interval), cl.interval)
	end := req.End
	if end == 0 {
		end = time.Now().UnixMilli()
	}
	return apiHistoryResult{Symbol: sym, Interval: iv, Source: a.feedMeta(sym).Source, End: end, Bars: []apiBar{}}
}

func (a *application) apiHistory(ctx context.Context, req apiHistoryRequest) (apiHistoryResult, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	result := apiHistoryResult{Symbol: req.Symbol, Interval: req.Interval, End: req.End, Bars: []apiBar{}}
	if result.End == 0 {
		result.End = time.Now().UnixMilli()
	}
	fail := func(err error) (apiHistoryResult, error) {
		result.Error = historyError(err)
		result.Reason = result.Error.Code
		return result, result.Error
	}
	type snapshot struct {
		result apiHistoryResult
		feed   market.Feed
		err    error
	}
	ready := make(chan snapshot, 1)
	if err := a.callMain(ctx, func() {
		s := snapshot{result: a.apiHistoryQuery(req)}
		switch {
		case req.Limit < 1 || req.Limit > 5000:
			s.err = &apiHistoryError{Code: "invalid_params", Message: "limit must be between 1 and 5000"}
		case req.Start < 0 || req.End < 0:
			s.err = &apiHistoryError{Code: "invalid_params", Message: "start and end must be nonnegative Unix milliseconds"}
		case req.Start > s.result.End:
			s.err = &apiHistoryError{Code: "invalid_params", Message: "start must not exceed end"}
		case strings.IndexFunc(s.result.Symbol, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) >= 0:
			s.err = &apiHistoryError{Code: "invalid_params", Message: "invalid symbol"}
		default:
			if _, ok := intervalOf(s.result.Interval); !ok {
				s.err = &apiHistoryError{Code: "invalid_params", Message: "invalid interval"}
			}
		}
		if s.err == nil {
			s.feed = a.barFeedFor(s.result.Symbol, s.result.Interval)
		}
		ready <- s
	}); err != nil {
		return fail(err)
	}
	s := <-ready
	result = s.result
	if s.err != nil {
		return fail(s.err)
	}
	byTime := make(map[int64]apiBar, req.Limit)
	cursor := result.End
	for {
		if err := ctx.Err(); err != nil {
			return fail(err)
		}
		pageSize := min(fullPageBars, req.Limit-len(byTime))
		var page []market.Bar
		var err error
		if req.End == 0 && len(byTime) == 0 && cursor == result.End {
			page, err = initialKlines(ctx, s.feed, result.Symbol, result.Interval, pageSize, nil)
		} else {
			page, err = s.feed.Klines(ctx, result.Symbol, result.Interval, cursor, pageSize)
		}
		oldest := cursor
		progress := false
		for _, b := range page {
			if b.T < 0 || b.T > cursor {
				continue
			}
			oldest = min(oldest, b.T)
			progress = true
			if b.T >= req.Start {
				byTime[b.T] = apiBar{T: b.T, O: b.O, H: b.H, L: b.L, C: b.C, V: b.V}
			}
		}
		result.Bars = result.Bars[:0]
		for _, b := range byTime {
			result.Bars = append(result.Bars, b)
		}
		slices.SortFunc(result.Bars, func(a, b apiBar) int { return cmp.Compare(a.T, b.T) })
		if len(result.Bars) > req.Limit {
			result.Bars = result.Bars[len(result.Bars)-req.Limit:]
		}
		result.Count = len(result.Bars)
		result.NextEnd = nil
		if result.Count > 0 && result.Bars[0].T > req.Start {
			next := result.Bars[0].T - 1
			result.NextEnd = &next
		}
		if progress && oldest <= req.Start && len(byTime) <= req.Limit {
			result.NextEnd = nil
		}
		if err != nil {
			return fail(err)
		}
		if err := ctx.Err(); err != nil {
			return fail(err)
		}
		if len(page) == 0 {
			result.NextEnd = nil
			result.Reason = "upstream_empty"
			return result, nil
		}
		if !progress {
			return fail(&apiHistoryError{Code: "no_progress", Message: "upstream page did not advance the history cursor"})
		}
		if oldest <= req.Start && len(byTime) <= req.Limit {
			result.Reason = "start_reached"
			return result, nil
		}
		if result.Count == req.Limit {
			result.Reason = "limit"
			return result, nil
		}
		cursor = oldest - 1
	}
}

func parseHistoryQuery(raw string) (apiHistoryRequest, error) {
	req := apiHistoryRequest{Limit: 200}
	q, err := url.ParseQuery(raw)
	if values := q["symbol"]; len(values) == 1 {
		req.Symbol = values[0]
	}
	if values := q["interval"]; len(values) == 1 {
		req.Interval = values[0]
	}
	if values := q["end"]; len(values) == 1 {
		req.End, _ = strconv.ParseInt(values[0], 10, 64)
	}
	invalid := func(message string) (apiHistoryRequest, error) {
		return req, &apiHistoryError{Code: "invalid_params", Message: message}
	}
	if err != nil {
		return invalid("invalid query: " + err.Error())
	}
	for key, values := range q {
		switch key {
		case "symbol", "interval", "start", "end", "limit":
		default:
			return invalid("unknown query parameter: " + key)
		}
		if len(values) != 1 {
			return invalid("repeated query parameter: " + key)
		}
		value := values[0]
		if value == "" || strings.TrimSpace(value) != value {
			return invalid("invalid " + key)
		}
		switch key {
		case "start", "end", "limit":
			for _, c := range value {
				if c < '0' || c > '9' {
					return invalid("invalid " + key)
				}
			}
			n, err := strconv.ParseInt(value, 10, 64)
			if err != nil {
				return invalid("invalid " + key)
			}
			switch key {
			case "start":
				req.Start = n
			case "end":
				req.End = n
			case "limit":
				if n < 1 || n > 5000 {
					return invalid("limit must be between 1 and 5000")
				}
				req.Limit = int(n)
			}
		}
	}
	return req, nil
}

func (a *application) handleAPIHistory(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeAPIError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	req, err := parseHistoryQuery(r.URL.RawQuery)
	if err != nil {
		ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
		defer cancel()
		ready := make(chan apiHistoryResult, 1)
		result := apiHistoryResult{Symbol: req.Symbol, Interval: req.Interval, End: req.End, Bars: []apiBar{}}
		if mainErr := a.callMain(ctx, func() { ready <- a.apiHistoryQuery(req) }); mainErr == nil {
			result = <-ready
		}
		result.Error, result.Reason = historyError(err), "invalid_params"
		writeAPIJSON(w, http.StatusBadRequest, result)
		return
	}
	result, err := a.apiHistory(r.Context(), req)
	status := http.StatusOK
	if err != nil {
		switch {
		case result.Error.Code == "invalid_params":
			status = http.StatusBadRequest
		case result.Count > 0:
		case result.Error.Code == "deadline_exceeded":
			status = http.StatusGatewayTimeout
		case result.Error.Code == "context_canceled":
			status = http.StatusServiceUnavailable
		case result.Error.UpstreamStatus == http.StatusTooManyRequests:
			status = http.StatusTooManyRequests
		default:
			status = http.StatusBadGateway
		}
	}
	if result.Error != nil && result.Error.RetryAfterMs > 0 {
		w.Header().Set("Retry-After", strconv.FormatInt((result.Error.RetryAfterMs+999)/1000, 10))
	}
	writeAPIJSON(w, status, result)
}
