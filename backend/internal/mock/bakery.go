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
	case "/orgs/org/projects/orchard/backends/sstate/objects":
		page := object{"items": []object{{"key": "0/sstate:kernel:a:6.1:r0:a:12:aa_package.tar", "size_bytes": 2 << 20}}, "next_cursor": "0"}
		if r.FormValue("after_key") == "0" {
			page = object{"items": []object{{"key": "0/sstate:lib:a:1.0:r0:a:12:bb_package.tar", "size_bytes": 1 << 20}}}
		}
		answer(w, r, page)
	default:
		// This account may not see it.
		w.WriteHeader(http.StatusForbidden)
	}
}
