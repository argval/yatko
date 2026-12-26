package middleware

import "net/http"

// HeadAsGet routes HEAD requests as GET, because Gin does not match HEAD to GET routes.
// It changes a copy of the request, so net/http still sees HEAD and sends no body.
func HeadAsGet(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodHead {
			r = r.WithContext(r.Context())
			r.Method = http.MethodGet
		}
		next.ServeHTTP(w, r)
	})
}
