package auth

import (
	"crypto/subtle"
	"net/http"
)

type Creds struct {
	Username string
	Password string
}

func Require(c Creds, next http.Handler) http.Handler {
	if c.Username == "" {
		return next
	}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		username, password, ok := r.BasicAuth()

		if r.URL.Path == "/health" {
			next.ServeHTTP(w, r)
			return
		}

		if !ok ||
			subtle.ConstantTimeCompare([]byte(c.Username), []byte(username)) != 1 ||
			subtle.ConstantTimeCompare([]byte(c.Password), []byte(password)) != 1 {
			w.Header().Set("WWW-Authenticate", `Basic realm="smologdb"`)
			http.Error(w, "Unauthorized", http.StatusUnauthorized)
			return
		}

		next.ServeHTTP(w, r)
	})
}

type Transport struct {
	Creds Creds
	Base  http.RoundTripper
}

func (t *Transport) RoundTrip(r *http.Request) (*http.Response, error) {
	if t.Creds.Username == "" || r.Response != nil {
		return t.Base.RoundTrip(r)
	}
	c := r.Clone(r.Context())
	c.SetBasicAuth(t.Creds.Username, t.Creds.Password)
	return t.Base.RoundTrip(c)
}
