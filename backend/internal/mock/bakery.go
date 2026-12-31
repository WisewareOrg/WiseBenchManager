package mock

import "net/http"

// bakery answers for a bakery whose projects are given; what is in orchard is written here.
func bakery(w http.ResponseWriter, r *http.Request, path string, projects []object) {
	if path == "/auth/dev-login" && r.Method == http.MethodPost {
		http.SetCookie(w, &http.Cookie{Name: "bakery_session", Value: "mock", Path: "/", HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode})
		return
	}
	if c, err := r.Cookie("bakery_session"); err != nil || c.Value != "mock" {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	switch path {
	case "/orgs/org/projects":
		answer(w, r, object{"items": projects})
	case "/orgs/org/projects/orchard/usage":
		answer(w, r, object{"items": []object{{"kind": "sstate", "objects_count": 2, "logical_bytes": 3 << 20, "measured_at": "2030-01-01T00:00:00Z", "retention_window": "2160h0m0s"}}})
	case "/orgs/org/projects/orchard/backends":
		answer(w, r, object{"items": []object{{"kind": "sstate", "enabled": true}}})
	case "/orgs/org/projects/orchard/backends/sstate/objects":
		page := object{"items": []object{{"key": "0/sstate:kernel:a:6.1:r0:a:12:aa_package.tar", "size_bytes": 2 << 20}}, "next_cursor": "0"}
		if r.FormValue("after_key") == "0" {
			page = object{"items": []object{{"key": "0/sstate:lib:a:1.0:r0:a:12:bb_package.tar", "size_bytes": 1 << 20}}}
		}
		answer(w, r, page)
	case "/instance":
		answer(w, r, object{"gc_enabled": true, "gc_interval": "6h0m0s", "gc_grace_period": "24h0m0s"})
	default:
		// This account may not see it.
		w.WriteHeader(http.StatusForbidden)
	}
}
