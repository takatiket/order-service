package duitku

import (
	"encoding/json"
	"net/http"

	pkgHttp "go-projects/order-service/pkg/http"
)

// maxLoggedBody membatasi ukuran body yang disimpan di gateway_requests supaya
// callback sampah berukuran besar tidak membengkakkan tabel.
const maxLoggedBody = 16 << 10

func truncate(s string) string {
	if len(s) <= maxLoggedBody {
		return s
	}
	return s[:maxLoggedBody] + "...[truncated]"
}

func headerJSON(h http.Header) string {
	if len(h) == 0 {
		return ""
	}
	b, err := json.Marshal(h)
	if err != nil {
		return ""
	}
	return string(b)
}

// responseText: body response, atau pesan error bila tidak ada response.
func responseText(ex pkgHttp.Exchange, err error) string {
	if len(ex.ResponseBody) == 0 && err != nil {
		return err.Error()
	}
	return string(ex.ResponseBody)
}

func responseCode(ex pkgHttp.Exchange) *int {
	if ex.StatusCode == 0 {
		return nil
	}
	code := ex.StatusCode
	return &code
}
