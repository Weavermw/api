// Package paychangu is a minimal client for the PayChangu hosted checkout API.
// Docs: https://developer.paychangu.com — payment is initiated server-side and
// the customer is redirected to the returned checkout_url.
package paychangu

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"time"
)

// Client talks to the PayChangu REST API.
type Client struct {
	secret string
	base   string
	http   *http.Client
}

// New builds a client from the environment:
//   PAYCHANGU_SECRET_KEY  — required (sec-... or sec-test-...)
//   PAYCHANGU_BASE_URL    — optional, defaults to https://api.paychangu.com
func New() *Client {
	base := os.Getenv("PAYCHANGU_BASE_URL")
	if base == "" {
		base = "https://api.paychangu.com"
	}
	return &Client{
		secret: os.Getenv("PAYCHANGU_SECRET_KEY"),
		base:   base,
		http:   &http.Client{Timeout: 30 * time.Second},
	}
}

// Enabled reports whether a secret key is configured.
func (c *Client) Enabled() bool { return c.secret != "" }

// InitiateRequest mirrors POST /payment.
type InitiateRequest struct {
	Amount       string `json:"amount"`
	Currency     string `json:"currency"`
	TxRef        string `json:"tx_ref"`
	FirstName    string `json:"first_name,omitempty"`
	LastName     string `json:"last_name,omitempty"`
	Email        string `json:"email,omitempty"`
	CallbackURL  string `json:"callback_url"`
	ReturnURL    string `json:"return_url"`
	Meta         []string `json:"meta,omitempty"`
	Title        string `json:"title,omitempty"`
	Description  string `json:"description,omitempty"`
}

type initiateResponse struct {
	Status  string `json:"status"`
	Message string `json:"message"`
	Data    struct {
		CheckoutURL string `json:"checkout_url"`
		CheckoutUrl string `json:"checkoutUrl"`
		URL         string `json:"url"`
		Data        struct {
			CheckoutURL string `json:"checkout_url"`
			TxRef       string `json:"tx_ref"`
			Status      string `json:"status"`
			Mode        string `json:"mode"`
		} `json:"data"`
	} `json:"data"`
}

// checkoutLink returns the hosted checkout URL regardless of which key
// PayChangu nests it under.
func (r *initiateResponse) checkoutLink() string {
	for _, u := range []string{r.Data.CheckoutURL, r.Data.CheckoutUrl, r.Data.URL, r.Data.Data.CheckoutURL} {
		if u != "" {
			return u
		}
	}
	return ""
}

// Initiate creates a hosted checkout session and returns the checkout URL.
func (c *Client) Initiate(ctx context.Context, req InitiateRequest) (string, error) {
	body, _ := json.Marshal(req)
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base+"/payment", bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Authorization", "Bearer "+c.secret)

	resp, err := c.http.Do(httpReq)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))

	var out initiateResponse
	if err := json.Unmarshal(raw, &out); err != nil {
		return "", fmt.Errorf("paychangu: bad response: %s", raw[:min(len(raw), 200)])
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 || out.checkoutLink() == "" {
		return "", fmt.Errorf("paychangu: %s | raw: %s", out.Message, string(raw[:min(len(raw), 500)]))
	}
	return out.checkoutLink(), nil
}

// Verify fetches the final status of a transaction by tx_ref.
// Returns the transaction status string ("success", "failed", "pending", ...).
func (c *Client) Verify(ctx context.Context, txRef string) (string, error) {
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+"/verify-payment/"+txRef, nil)
	if err != nil {
		return "", err
	}
	httpReq.Header.Set("Authorization", "Bearer "+c.secret)

	resp, err := c.http.Do(httpReq)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))

	var out struct {
		Status string `json:"status"`
		Data   struct {
			Status string `json:"status"`
		} `json:"data"`
		Message string `json:"message"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return "", fmt.Errorf("paychangu verify: bad response")
	}
	if out.Data.Status == "" {
		return "", fmt.Errorf("paychangu verify: %s", out.Message)
	}
	return out.Data.Status, nil
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}
