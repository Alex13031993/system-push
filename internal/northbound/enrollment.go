// SPDX-License-Identifier: AGPL-3.0-only

package northbound

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strings"
)

type enrollmentResponse struct {
	header http.Header
	body   bytes.Buffer
	code   int
}

func (v *enrollmentResponse) Header() http.Header  { return v.header }
func (v *enrollmentResponse) WriteHeader(code int) { v.code = code }
func (v *enrollmentResponse) Write(b []byte) (int, error) {
	if v.code == 0 {
		v.code = 200
	}
	if v.body.Len()+len(b) > 32768 {
		return 0, http.ErrContentLength
	}
	return v.body.Write(b)
}
func (h *Handler) enrollment(w http.ResponseWriter, r *http.Request) {
	if h.Enrollment == nil {
		h.failure(w, r, bad(503, "ENROLLMENT_UNAVAILABLE"))
		return
	}
	copy := r.Clone(r.Context())
	u := *r.URL
	u.Path = strings.Replace(u.Path, "/v4/", "/v3/", 1)
	copy.URL = &u
	capture := &enrollmentResponse{header: make(http.Header)}
	h.Enrollment.ServeHTTP(capture, copy)
	if capture.code >= 400 {
		var old struct {
			Code string `json:"error"`
		}
		if json.Unmarshal(capture.body.Bytes(), &old) != nil || old.Code == "" {
			old.Code = "ENROLLMENT_FAILED"
		}
		h.failure(w, r, bad(capture.code, old.Code))
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(capture.code)
	_, _ = w.Write(capture.body.Bytes())
}
