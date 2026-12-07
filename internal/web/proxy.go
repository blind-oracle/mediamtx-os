package web

import (
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
)

// proxy forwards /<prefix>/... to a MediaMTX HTTP server on loopback, so the
// browser needs no CORS setup and never sees stream credentials (MediaMTX
// allows reading from localhost). Publishing endpoints are blocked.
func (s *Server) proxy(prefix string, target *url.URL) http.Handler {
	rp := &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(target)
			p := strings.TrimPrefix(pr.In.URL.Path, prefix)
			if p == "" {
				p = "/"
			}
			pr.Out.URL.Path = p
			pr.Out.URL.RawPath = ""
			pr.Out.Host = target.Host
			// Never forward our session cookie or any credentials.
			pr.Out.Header.Del("Cookie")
			pr.Out.Header.Del("Authorization")
			pr.Out.Header.Del("X-CSRF-Token")
		},
		ModifyResponse: func(resp *http.Response) error {
			// MediaMTX answers with absolute paths: the WHEP session URL
			// (/cam/whep/<id>) and the trailing-slash redirect (/cam/).
			if loc := resp.Header.Get("Location"); strings.HasPrefix(loc, "/") && !strings.HasPrefix(loc, "//") {
				resp.Header.Set("Location", prefix+loc)
			}
			resp.Header.Del("Access-Control-Allow-Origin")
			return nil
		},
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			http.Error(w, "MediaMTX is not reachable (is the camera service running?)", http.StatusBadGateway)
		},
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := strings.TrimPrefix(r.URL.Path, prefix)
		if strings.HasSuffix(p, "/publish") || strings.Contains(p, "/whip") || strings.Contains(p, "..") {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		rp.ServeHTTP(w, r)
	})
}
