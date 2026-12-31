// Package exness signs requests to Exness's Trader API 1.0.2 and finds the
// account's Access Point, for the market data (package market) and the
// trading (package trading) that both read the one account.
//
// Every request carries six headers: EXN-API-KEY, EXN-IDEMPOTENCY-KEY,
// EXN-TIMESTAMP, EXN-SIGN-VERSION (1), EXN-DATA, a base64url JSON payload of
// the key, the idempotency key, the time, the version, the method, the path
// with its query and the body's SHA-256, and EXN-SIGN, the payload's Ed25519
// signature. Reads send an empty idempotency key; writes a fresh one.
package exness

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"

	"candle/lang"
)

// Credentials are an Exness trading account's: the Gateway host Key
// Management shows, the account's number, the API key and its signing key
// (Exness's 128 hex digits, or a PKCS#8 PEM Ed25519 key).
type Credentials struct {
	Gateway, AccountID, APIKey, Secret string
}

// Ready is whether every field is filled in.
func (c Credentials) Ready() bool {
	return strings.TrimSpace(c.Gateway) != "" && strings.TrimSpace(c.AccountID) != "" && strings.TrimSpace(c.APIKey) != "" && strings.TrimSpace(c.Secret) != ""
}

// Validate tells what is wrong with the credentials, as the user can fix it.
func (c Credentials) Validate() error {
	if !c.Ready() {
		return errors.New(lang.T("Exness 需要 Gateway 地址、账户 ID、API Key 和签名私钥"))
	}
	if _, err := strconv.ParseUint(strings.TrimSpace(c.AccountID), 10, 64); err != nil {
		return errors.New(lang.T("Exness 账户 ID 应为纯数字"))
	}
	if u, err := url.Parse(strings.TrimSpace(c.Gateway)); err != nil || u.Scheme != "https" && u.Scheme != "http" || u.Host == "" {
		return errors.New(lang.T("Exness Gateway 地址应为 https:// 开头的网址"))
	}
	_, err := ParseKey(c.Secret)
	return err
}

// ParseKey reads the signing key: the 128 hex digits Exness generates (the
// Ed25519 seed, then the public key), or an unencrypted PKCS#8 PEM.
func ParseKey(secret string) (ed25519.PrivateKey, error) {
	s := strings.TrimSpace(secret)
	if strings.Contains(s, "-----BEGIN") {
		block, _ := pem.Decode([]byte(s))
		if block == nil {
			return nil, errors.New(lang.T("Exness 私钥不是有效的 PEM"))
		}
		k, err := x509.ParsePKCS8PrivateKey(block.Bytes)
		if err != nil {
			return nil, errors.New(lang.T("Exness 私钥不是有效的 PEM"))
		}
		key, ok := k.(ed25519.PrivateKey)
		if !ok {
			return nil, errors.New(lang.T("Exness 私钥必须是 Ed25519 密钥"))
		}
		return key, nil
	}
	raw, err := hex.DecodeString(s)
	if err != nil || len(raw) != ed25519.PrivateKeySize {
		return nil, errors.New(lang.T("Exness 私钥应为 128 位十六进制或 PKCS#8 PEM"))
	}
	key := ed25519.NewKeyFromSeed(raw[:ed25519.SeedSize])
	if !bytes.Equal(key.Public().(ed25519.PublicKey), raw[ed25519.SeedSize:]) {
		return nil, errors.New(lang.T("Exness 私钥的后 32 字节与公钥不符"))
	}
	return key, nil
}

var b64 = base64.RawURLEncoding

// payload is what EXN-DATA carries, its fields in the order Exness documents.
type payload struct {
	APIKey         string `json:"api_key"`
	IdempotencyKey string `json:"idempotency_key"`
	Timestamp      int64  `json:"timestamp"`
	SignVersion    int    `json:"sign_version"`
	Method         string `json:"method"`
	Path           string `json:"path"`
	BodyHash       string `json:"body_hash"`
}

// Sign is the six signing headers of a request: path is its path and query
// exactly as sent, body its bytes, idem "" for a read.
func Sign(key ed25519.PrivateKey, apiKey, idem, method, path string, body []byte, ts int64) http.Header {
	sum := sha256.Sum256(body)
	data, _ := json.Marshal(payload{apiKey, idem, ts, 1, strings.ToUpper(method), path, b64.EncodeToString(sum[:])})
	h := http.Header{}
	h.Set("EXN-API-KEY", apiKey)
	h["Exn-Idempotency-Key"] = []string{idem} // sent even when empty, as reads must
	h.Set("EXN-TIMESTAMP", strconv.FormatInt(ts, 10))
	h.Set("EXN-SIGN-VERSION", "1")
	h.Set("EXN-DATA", b64.EncodeToString(data))
	h.Set("EXN-SIGN", b64.EncodeToString(ed25519.Sign(key, data)))
	return h
}

// IdempotencyKey is a fresh key for a write: "ob-" and 24 hex digits, within
// the 5 to 128 characters of [A-Za-z0-9._~-] Exness takes.
func IdempotencyKey() string {
	b := make([]byte, 12)
	rand.Read(b)
	return "ob-" + hex.EncodeToString(b)
}

// Client makes signed requests for one account.
type Client struct {
	HTTP  *http.Client
	Creds Credentials
	Now   func() time.Time // nil: time.Now
	// Urgent sends reads even while a throttle holds them back: those an
	// order waits on. Writes always go out.
	Urgent bool
}

const userAgent = "OpenBar"

// wsSubprotocol is the Sec-WebSocket-Protocol Exness requires on its signed
// streams. If the client does not offer it, the gateway still answers 101 but
// names that protocol, and coder/websocket drops the connection as a protocol
// violation -- so no ticks (and no watchlist prices) ever arrive.
const wsSubprotocol = "exness-ws-protocol"

// WSSubprotocol is the subprotocol the streams require, exposed for the
// offline test server to mirror the gateway's negotiation.
func WSSubprotocol() string { return wsSubprotocol }

// accessPoints are the accounts' Access Points by Gateway, account and key:
// discovery is rate limited, so each is asked for once a run.
var accessPoints sync.Map

// throttles are when what Exness throttled may be asked for again: a whole
// host, or one endpoint of it for one key. Every Client shares them, as the
// charts and the account share the limits.
var throttles sync.Map

func (c *Client) endpoint(base, method, path string) string {
	path, _, _ = strings.Cut(path, "?")
	return c.Creds.APIKey + " " + method + " " + base + path
}

// held is the error of a read of an endpoint still throttled, nil when it
// may be sent. Exness asks clients to wait a throttle out, not to retry into it.
func (c *Client) held(base, method, path string) error {
	if c.Urgent || method != http.MethodGet {
		return nil
	}
	for _, key := range []string{base, c.endpoint(base, method, path)} {
		if e, ok := throttles.Load(key); ok && c.now().Before(e.(*Error).RetryAt) {
			return e.(*Error)
		}
	}
	return nil
}

// refused reads an error reply, and notes until when a 429 holds reads back:
// the endpoint for its own quota, else (the platform's, or Cloudflare's 1015
// in front of it) the host.
func (c *Client) refused(base, method, path string, res *http.Response, data []byte) error {
	e := parseError(res.StatusCode, data)
	if e.Status != http.StatusTooManyRequests {
		return e
	}
	key, rest := base, time.Minute
	if e.Name == "REQUEST_RATE_LIMIT" {
		key, rest = c.endpoint(base, method, path), 10*time.Second
	}
	if s, err := strconv.Atoi(res.Header.Get("Retry-After")); err == nil && s > 0 {
		rest = time.Duration(s) * time.Second
	}
	if at := c.now().Add(rest); at.After(e.RetryAt) {
		e.RetryAt = at
	}
	throttles.Store(key, e)
	return e
}

func (c *Client) now() time.Time {
	if c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

func (c *Client) http() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	return http.DefaultClient
}

func (c *Client) key() (ed25519.PrivateKey, error) {
	if err := c.Creds.Validate(); err != nil {
		return nil, err
	}
	return ParseKey(c.Creds.Secret)
}

// AccessPoint is the account's REST base URL, found through the Gateway the
// first time and kept.
func (c *Client) AccessPoint(ctx context.Context) (string, error) {
	gateway := strings.TrimRight(strings.TrimSpace(c.Creds.Gateway), "/")
	account := strings.TrimSpace(c.Creds.AccountID)
	cacheKey := gateway + "|" + account + "|" + c.Creds.APIKey
	if ap, ok := accessPoints.Load(cacheKey); ok {
		return ap.(string), nil
	}
	body, err := c.send(ctx, gateway, http.MethodGet, "/v1/trading/access-point?account_id="+url.QueryEscape(account), nil, "")
	if err != nil {
		return "", err
	}
	var got struct {
		AccessPoint string `json:"access_point"`
	}
	if json.Unmarshal(body, &got) != nil || got.AccessPoint == "" {
		return "", errors.New(lang.T("Exness Gateway 没有返回 Access Point"))
	}
	ap := strings.TrimRight(got.AccessPoint, "/")
	accessPoints.Store(cacheKey, ap)
	return ap, nil
}

// Do sends a signed request to the account's Access Point: path holds the
// query, body is marshaled to JSON when not nil, idem is "" for a read. It
// answers the body of a 2xx reply, or an *Error.
func (c *Client) Do(ctx context.Context, method, path string, body any, idem string) ([]byte, error) {
	ap, err := c.AccessPoint(ctx)
	if err != nil {
		return nil, err
	}
	var raw []byte
	if body != nil {
		if raw, err = json.Marshal(body); err != nil {
			return nil, err
		}
	}
	return c.send(ctx, ap, method, path, raw, idem)
}

// Account is the path of the account's own resource under prefix, as
// "/v1/trading/accounts/123/" + rest.
func (c *Client) Account(prefix, rest string) string {
	return prefix + "/accounts/" + url.PathEscape(strings.TrimSpace(c.Creds.AccountID)) + rest
}

// signatureRetries re-signs and resends a request whose signature the venue
// rejected as stale. A slow route or a machine whose clock is a couple of
// seconds off can age EXN-TIMESTAMP past the accepted window between signing
// and arrival (seen on real Exness: "timestamp outside allowed window"). The
// key, method, path, body and — importantly — the idempotency key stay the
// same across tries, so a retried write cannot be placed twice.
const signatureRetries = 2

func (c *Client) send(ctx context.Context, base, method, path string, body []byte, idem string) ([]byte, error) {
	key, err := c.key()
	if err != nil {
		return nil, err
	}
	if err := c.held(base, method, path); err != nil {
		return nil, err
	}
	for attempt := 0; ; attempt++ {
		req, err := http.NewRequestWithContext(ctx, method, base+path, bytes.NewReader(body))
		if err != nil {
			return nil, err
		}
		// A fresh timestamp on every try: that is the whole point of the retry.
		for k, v := range Sign(key, c.Creds.APIKey, idem, method, path, body, c.now().UnixMilli()) {
			req.Header[k] = v
		}
		req.Header.Set("User-Agent", userAgent)
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		res, err := c.http().Do(req)
		if err != nil {
			return nil, err
		}
		data, err := io.ReadAll(io.LimitReader(res.Body, 8<<20))
		res.Body.Close()
		if err != nil {
			return nil, err
		}
		if res.StatusCode/100 == 2 {
			return data, nil
		}
		reply := c.refused(base, method, path, res, data)
		var apiErr *Error
		if !errors.As(reply, &apiErr) || apiErr.Name != "AUTH_INVALID_SIGNATURE" ||
			!staleSignature(apiErr.Description) || attempt >= signatureRetries {
			return nil, reply
		}
		// Another clock reading, then a short pause so a briefly slow route
		// has time to clear. Both respect the caller's deadline.
		pause := time.NewTimer(120 * time.Millisecond)
		select {
		case <-ctx.Done():
			pause.Stop()
			return nil, ctx.Err()
		case <-pause.C:
		}
	}
}

// staleSignature is whether the venue rejected the timestamp, as opposed to
// a genuinely wrong key: only the former is worth re-signing. Exness sends
// "timestamp outside allowed window" in English; accept its Chinese wording
// too so the retry works in either display language.
func staleSignature(description string) bool {
	d := strings.ToLower(description)
	return strings.Contains(d, "timestamp") || strings.Contains(d, "时间戳") || strings.Contains(d, "时间")
}

// Dial opens a signed WebSocket to the account's Access Point at path.
func (c *Client) Dial(ctx context.Context, path string) (*websocket.Conn, error) {
	key, err := c.key()
	if err != nil {
		return nil, err
	}
	ap, err := c.AccessPoint(ctx)
	if err != nil {
		return nil, err
	}
	if err := c.held(ap, http.MethodGet, path); err != nil {
		return nil, err
	}
	u := "wss" + strings.TrimPrefix(strings.TrimPrefix(ap, "https"), "http")
	if strings.HasPrefix(ap, "http://") { // a test server
		u = "ws" + strings.TrimPrefix(ap, "http")
	}
	for attempt := 0; ; attempt++ {
		// A fresh timestamp on every try: a slow route can age the signature
		// past Exness's window before the handshake arrives (the same stale
		// signature the REST send() re-signs).
		h := Sign(key, c.Creds.APIKey, "", http.MethodGet, path, nil, c.now().UnixMilli())
		h.Set("User-Agent", userAgent)
		// Exness's streams answer the 101 handshake with
		// Sec-WebSocket-Protocol: exness-ws-protocol. coder/websocket rejects
		// a subprotocol the client did not offer ("unexpected
		// Sec-WebSocket-Protocol") and drops the connection, so the price
		// stream never delivers a tick. Offer it explicitly: the gateway then
		// completes the handshake and quotes flow to the watchlist.
		conn, res, err := websocket.Dial(ctx, u+path, &websocket.DialOptions{
			HTTPClient: c.HTTP, HTTPHeader: h,
			Subprotocols: []string{wsSubprotocol},
		})
		if err == nil {
			conn.SetReadLimit(1 << 20)
			return conn, nil
		}
		reply := err
		if res != nil && res.Body != nil {
			data, _ := io.ReadAll(io.LimitReader(res.Body, 1<<16))
			reply = c.refused(ap, http.MethodGet, path, res, data)
		}
		var apiErr *Error
		if !errors.As(reply, &apiErr) || apiErr.Name != "AUTH_INVALID_SIGNATURE" ||
			!staleSignature(apiErr.Description) || attempt >= signatureRetries {
			return nil, reply
		}
		pause := time.NewTimer(120 * time.Millisecond)
		select {
		case <-ctx.Done():
			pause.Stop()
			return nil, ctx.Err()
		case <-pause.C:
		}
	}
}

// Error is an Exness API error: its public code and name, and the HTTP
// status it came with (0 for an asynchronous result or a WebSocket reply).
type Error struct {
	Status      int
	Code        int
	Name        string
	Description string
	RetryAt     time.Time // when a throttled request may be sent again; zero for other errors
}

func (e *Error) Error() string {
	text := Message(e.Name)
	if text == "" {
		text = e.Description
	}
	if text == "" && e.Status != 0 {
		text = http.StatusText(e.Status)
	}
	if !e.RetryAt.IsZero() {
		if e.Name == "" { // the page of the network in front of the API
			text = Message("SYSTEM_RATE_LIMIT")
		}
		text = lang.F("%s（%s 后可重试）", text, e.RetryAt.Local().Format("15:04:05"))
	}
	if e.Name == "" {
		return fmt.Sprintf("Exness HTTP %d: %s", e.Status, text)
	}
	return fmt.Sprintf("Exness %s (%d): %s", e.Name, e.Code, text)
}

// parseError reads an error reply: {code, error_message, description}, or
// a page from the network in front of the API.
func parseError(status int, data []byte) *Error {
	var got struct {
		Code         int    `json:"code"`
		ErrorCode    int    `json:"error_code"`
		ErrorMessage string `json:"error_message"`
		Description  string `json:"description"`
		RetryAfter   any    `json:"retry_after"` // AUTH_RATE_LIMIT's, a UTC time
	}
	if json.Unmarshal(data, &got) != nil {
		text := strings.TrimSpace(string(data))
		if len(text) > 200 {
			text = text[:200]
		}
		return &Error{Status: status, Description: text}
	}
	e := &Error{Status: status, Code: max(got.Code, got.ErrorCode), Name: got.ErrorMessage, Description: got.Description}
	if s, ok := got.RetryAfter.(string); ok {
		e.RetryAt, _ = time.Parse(time.RFC3339, s)
	}
	return e
}

// Message is what a public error name means, in the language shown; "" for
// a name this build does not know.
func Message(name string) string {
	if m, ok := messages[name]; ok {
		return lang.T(m)
	}
	return ""
}

// messages are the public error codes of exness-trading.yaml's
// PublicApiErrorCode, by name.
var messages = map[string]string{
	"SYSTEM_RATE_LIMIT":                     "交易平台限流，请稍后再试",
	"SYSTEM_TEMPORARY_UNAVAILABLE":          "Exness 服务暂时不可用，请稍后再试",
	"SYSTEM_INTERNAL_ERROR":                 "Exness 内部错误，请稍后再试或联系 Exness 支持",
	"AUTH_RATE_LIMIT":                       "请求太频繁，已超出 API 配额",
	"AUTH_INVALID_API_KEY":                  "API Key 无效、已过期或与账户不匹配",
	"AUTH_INVALID_SIGNATURE":                "签名无效：请检查私钥是否与 API Key 对应、本机时间是否准确",
	"AUTH_PERMISSION_DENIED":                "API Key 没有这个账户、来源 IP 或操作的权限",
	"ACCOUNT_NOT_FOUND":                     "找不到这个交易账户，请检查账户 ID",
	"ACCOUNT_DISABLED":                      "账户已停用交易",
	"ACCOUNT_CLOSE_ONLY":                    "账户处于只能平仓状态",
	"REQUEST_INVALID":                       "请求无效",
	"REQUEST_INVALID_PARAMETERS":            "请求参数无效",
	"REQUEST_INVALID_PRICE":                 "价格无效或小数位超出品种精度",
	"REQUEST_INVALID_TIMEFRAME":             "不支持的 K 线周期",
	"REQUEST_INVALID_TIME_RANGE":            "K 线时间范围无效",
	"REQUEST_INVALID_COUNT":                 "K 线数量超出限制",
	"REQUEST_INVALID_LIMIT":                 "数量限制参数无效",
	"REQUEST_INVALID_CURSOR":                "分页游标无效",
	"REQUEST_INVALID_PRICE_TYPE":            "价格类型无效",
	"REQUEST_INVALID_FILTER_COMBINATION":    "筛选条件不能这样组合",
	"REQUEST_UNSUPPORTED_MEDIA_TYPE":        "请求格式不受支持",
	"REQUEST_METHOD_NOT_ALLOWED":            "不允许的请求方法",
	"REQUEST_ORDER_NOT_FOUND":               "订单不存在或已不能操作",
	"REQUEST_POSITION_NOT_FOUND":            "持仓不存在或已平仓",
	"REQUEST_OPERATION_NOT_FOUND":           "找不到这笔操作（操作状态只保留 24 小时）",
	"REQUEST_RATE_LIMIT":                    "请求太频繁，已超出 API 配额",
	"MARKET_INSTRUMENT_NOT_FOUND":           "账户没有这个品种",
	"MARKET_TRADE_DISABLED":                 "这个品种暂停交易",
	"MARKET_CLOSE_ONLY":                     "这个品种只能平仓",
	"MARKET_SESSION_CLOSED":                 "品种不在交易时段",
	"MARKET_NO_QUOTES":                      "品种暂无报价",
	"TRADING_RULE_INVALID_VOLUME":           "手数无效",
	"TRADING_RULE_VOLUME_TOO_SMALL":         "手数低于品种最小手数",
	"TRADING_RULE_VOLUME_TOO_LARGE":         "手数超过品种最大手数",
	"TRADING_RULE_INVALID_VOLUME_STEP":      "手数不符合品种的手数步长",
	"TRADING_RULE_INVALID_REMAINING_VOLUME": "平仓后剩余手数无效",
	"TRADING_RULE_INVALID_PRICE_LEVELS":     "价格、止损或止盈离现价太近或方向不对",
	"TRADING_RULE_INSUFFICIENT_MARGIN":      "保证金不足",
	"TRADING_RULE_MARGIN_LEVEL_TOO_LOW":     "保证金水平过低",
	"TRADING_RULE_OPERATION_RESTRICTED":     "账户或品种限制了这项操作",
	"TRADING_RULE_TOO_MANY_PENDING_ORDERS":  "挂单数量已达上限",
	"TRADING_RULE_TOO_MANY_OPEN_POSITIONS":  "持仓数量已达上限",
	"EXECUTION_REQUOTE":                     "价格已变动（重新报价），请重试",
	"EXECUTION_REJECTED":                    "成交被拒绝",
}
