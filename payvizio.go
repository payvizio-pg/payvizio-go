// Package payvizio is the Payvizio server SDK for Go. Zero third-party
// dependencies — uses crypto/hmac, net/http, encoding/json from the stdlib.
//
// Usage:
//
//	pv, _ := payvizio.New(payvizio.Options{APIKey: os.Getenv("PAYVIZIO_API_KEY")})
//	session, err := pv.Payments.Create(ctx, payvizio.PaymentRequest{
//	    OrderID: "ord_42", Amount: "1499.00", Currency: "INR",
//	}, payvizio.WithIdempotencyKey("create-ord_42"))
//
//	ok := pv.Webhooks.Verify(rawBody, r.Header.Get("X-Payvizio-Signature"), secret)
package payvizio

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	defaultBaseURL = "https://api.payvizio.com"
	defaultTimeout = 15 * time.Second
)

// Options carries client construction inputs.
type Options struct {
	APIKey     string
	BaseURL    string        // optional — defaults to api.payvizio.com
	Timeout    time.Duration // optional — defaults to 15s
	HTTPClient *http.Client  // optional — supply for custom TLS / retries
}

// Client is the Payvizio API client.
type Client struct {
	apiKey  string
	baseURL string
	http    *http.Client

	Payments *PaymentsAPI
	Refunds  *RefundsAPI
	Webhooks *WebhooksAPI
}

// Error is returned for non-2xx HTTP responses and decode errors.
type Error struct {
	Status int
	Code   string
	Msg    string
	Body   any
}

func (e *Error) Error() string {
	if e.Status > 0 {
		return fmt.Sprintf("payvizio: HTTP %d: %s", e.Status, e.Msg)
	}
	return "payvizio: " + e.Msg
}

// New constructs a Client. Returns an error when APIKey is empty.
func New(opts Options) (*Client, error) {
	if opts.APIKey == "" {
		return nil, errors.New("payvizio: APIKey is required")
	}
	timeout := opts.Timeout
	if timeout == 0 {
		timeout = defaultTimeout
	}
	httpc := opts.HTTPClient
	if httpc == nil {
		httpc = &http.Client{Timeout: timeout}
	}
	c := &Client{
		apiKey:  opts.APIKey,
		baseURL: strings.TrimRight(coalesce(opts.BaseURL, defaultBaseURL), "/"),
		http:    httpc,
	}
	c.Payments = &PaymentsAPI{c: c}
	c.Refunds = &RefundsAPI{c: c}
	c.Webhooks = &WebhooksAPI{}
	return c, nil
}

// callOption tweaks a single request (e.g. WithIdempotencyKey).
type callOption func(*callOpts)
type callOpts struct{ idempotencyKey string }

// WithIdempotencyKey adds the standard Idempotency-Key header to a single call.
func WithIdempotencyKey(key string) callOption {
	return func(o *callOpts) { o.idempotencyKey = key }
}

func (c *Client) do(ctx context.Context, method, path string, body any, dst any, opts ...callOption) error {
	var coopts callOpts
	for _, o := range opts {
		o(&coopts)
	}

	var bodyReader io.Reader
	if body != nil {
		buf, err := json.Marshal(body)
		if err != nil {
			return &Error{Msg: "encode: " + err.Error()}
		}
		bodyReader = bytes.NewReader(buf)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, bodyReader)
	if err != nil {
		return &Error{Msg: "request: " + err.Error()}
	}
	req.Header.Set("Authorization", "Bearer "+c.apiKey)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if coopts.idempotencyKey != "" {
		req.Header.Set("Idempotency-Key", coopts.idempotencyKey)
	}

	resp, err := c.http.Do(req)
	if err != nil {
		return &Error{Msg: "send: " + err.Error()}
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		var parsed map[string]any
		_ = json.Unmarshal(raw, &parsed)
		msg, _ := parsed["error"].(string)
		if msg == "" {
			msg, _ = parsed["message"].(string)
		}
		if msg == "" {
			msg = http.StatusText(resp.StatusCode)
		}
		code, _ := parsed["code"].(string)
		return &Error{Status: resp.StatusCode, Code: code, Msg: msg, Body: parsed}
	}
	if dst != nil && len(raw) > 0 {
		if err := json.Unmarshal(raw, dst); err != nil {
			return &Error{Msg: "decode: " + err.Error()}
		}
	}
	return nil
}

func coalesce(a, b string) string {
	if a == "" {
		return b
	}
	return a
}

// ── Payments ─────────────────────────────────────────────────────────

type PaymentRequest struct {
	MerchantID         string  `json:"merchantId,omitempty"`
	OrderID            string  `json:"orderId"`
	Amount             string  `json:"amount"`
	Currency           string  `json:"currency"`
	IdempotencyKey     string  `json:"idempotencyKey,omitempty"`
	CustomerName       string  `json:"customerName,omitempty"`
	CustomerEmail      string  `json:"customerEmail,omitempty"`
	CustomerPhone      string  `json:"customerPhone,omitempty"`
	ProductDescription string  `json:"productDescription,omitempty"`
	SuccessURL         string  `json:"successUrl,omitempty"`
	FailureURL         string  `json:"failureUrl,omitempty"`
}

type PaymentSession struct {
	SessionID        string `json:"sessionId"`
	MerchantID       string `json:"merchantId,omitempty"`
	OrderID          string `json:"orderId,omitempty"`
	Amount           string `json:"amount,omitempty"`
	Currency         string `json:"currency,omitempty"`
	Status           string `json:"status,omitempty"`
	Acquirer         string `json:"acquirer,omitempty"`
	GatewayReference string `json:"gatewayReference,omitempty"`
	RedirectURL      string `json:"redirectUrl,omitempty"`
}

type PaymentsAPI struct{ c *Client }

func (a *PaymentsAPI) Create(ctx context.Context, in PaymentRequest, opts ...callOption) (*PaymentSession, error) {
	out := &PaymentSession{}
	if err := a.c.do(ctx, http.MethodPost, "/api/payments", in, out, opts...); err != nil {
		return nil, err
	}
	return out, nil
}

func (a *PaymentsAPI) Get(ctx context.Context, sessionID string) (*PaymentSession, error) {
	out := &PaymentSession{}
	if err := a.c.do(ctx, http.MethodGet, "/api/payments/"+url.PathEscape(sessionID), nil, out); err != nil {
		return nil, err
	}
	return out, nil
}

// Capture an authorized session. Pass empty amount for full remaining capture.
func (a *PaymentsAPI) Capture(ctx context.Context, sessionID, amount string, opts ...callOption) error {
	body := map[string]any{}
	if amount != "" {
		body["amount"] = amount
	}
	return a.c.do(ctx, http.MethodPost, "/api/payments/"+url.PathEscape(sessionID)+"/capture", body, nil, opts...)
}

func (a *PaymentsAPI) Cancel(ctx context.Context, sessionID string) error {
	return a.c.do(ctx, http.MethodPost, "/api/payments/"+url.PathEscape(sessionID)+"/cancel", map[string]any{}, nil)
}

// ── Refunds ──────────────────────────────────────────────────────────

type RefundRequest struct {
	SessionID      string `json:"sessionId"`
	Amount         string `json:"amount"`
	Reason         string `json:"reason,omitempty"`
	IdempotencyKey string `json:"idempotencyKey,omitempty"`
}

type RefundsAPI struct{ c *Client }

func (a *RefundsAPI) Create(ctx context.Context, in RefundRequest, opts ...callOption) (any, error) {
	var out any
	if err := a.c.do(ctx, http.MethodPost, "/api/refunds", in, &out, opts...); err != nil {
		return nil, err
	}
	return out, nil
}

func (a *RefundsAPI) Get(ctx context.Context, refundID string) (any, error) {
	var out any
	if err := a.c.do(ctx, http.MethodGet, "/api/refunds/"+url.PathEscape(refundID), nil, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// ── Webhooks ─────────────────────────────────────────────────────────

type WebhooksAPI struct{}

// Verify performs a constant-time HMAC-SHA256 check on the webhook payload.
// Pass the *exact bytes* of the request body (do not re-marshal parsed JSON).
func (WebhooksAPI) Verify(rawBody []byte, signatureHex, secret string) bool {
	if len(rawBody) == 0 || signatureHex == "" || secret == "" {
		return false
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(rawBody)
	expected := hex.EncodeToString(mac.Sum(nil))
	return hmac.Equal([]byte(expected), []byte(signatureHex))
}
