package http

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
)

// Exchange adalah request & response mentah satu panggilan, dipakai klien yang
// perlu mencatatnya (mis. audit log payment gateway) sebelum di-decode.
// StatusCode 0 berarti tidak ada response (gagal konek / timeout).
type Exchange struct {
	RequestBody    []byte
	RequestHeader  http.Header
	StatusCode     int
	ResponseBody   []byte
	ResponseHeader http.Header
}

// Do mengirim request JSON ke path (relatif terhadap baseURL) dan men-decode
// response JSON ke out. body/out boleh nil (mis. POST tanpa payload/response
// body). Non-2xx dikembalikan sebagai *StatusError.
func (c *Client) Do(ctx context.Context, method, path string, body, out any) error {
	ex, err := c.Exchange(ctx, method, path, body)
	if err != nil {
		return err
	}
	return ex.Decode(out)
}

// Exchange mengirim request seperti Do tapi mengembalikan request & response
// mentah tanpa memeriksa status code. Error hanya untuk kegagalan sebelum
// response diterima (marshal, jaringan, timeout); Exchange tetap berisi
// request yang sudah disusun.
func (c *Client) Exchange(ctx context.Context, method, path string, body any) (Exchange, error) {
	var ex Exchange

	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return ex, err
		}
		ex.RequestBody = b
	}

	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, bytes.NewReader(ex.RequestBody))
	if err != nil {
		return ex, err
	}
	req.Header.Set("Content-Type", "application/json")
	for k, v := range c.headers {
		req.Header.Set(k, v)
	}
	ex.RequestHeader = req.Header.Clone()

	resp, err := c.http.Do(req)
	if err != nil {
		return ex, fmt.Errorf("%s: %w", c.baseURL, err)
	}
	defer resp.Body.Close()

	ex.StatusCode = resp.StatusCode
	ex.ResponseHeader = resp.Header.Clone()
	ex.ResponseBody, err = io.ReadAll(resp.Body)
	if err != nil {
		return ex, fmt.Errorf("%s: read response: %w", c.baseURL, err)
	}

	return ex, nil
}

// Decode memetakan non-2xx ke *StatusError, selain itu men-decode body JSON ke
// out (out nil = abaikan body).
func (ex Exchange) Decode(out any) error {
	if ex.StatusCode < 200 || ex.StatusCode >= 300 {
		return &StatusError{StatusCode: ex.StatusCode, Body: ex.ResponseBody}
	}
	if out == nil || len(ex.ResponseBody) == 0 {
		return nil
	}
	return json.Unmarshal(ex.ResponseBody, out)
}
