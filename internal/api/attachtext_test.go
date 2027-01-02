package api

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humago"

	"github.com/TaliaMarine/dovecot-mailviewer/internal/auth"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/mailbox"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/search"
	"github.com/TaliaMarine/dovecot-mailviewer/internal/store/db"
)

type fakeAttachText struct {
	info search.AttachmentTextInfo
	err  error
	cerr error
}

func (f *fakeAttachText) ContentIDOf(context.Context, int64, string, uint32, uint32) (int64, error) {
	return 5, f.cerr
}
func (f *fakeAttachText) AttachmentText(context.Context, int64, int64, int) (search.AttachmentTextInfo, error) {
	return f.info, f.err
}

func attachTextServe(t *testing.T, f *fakeAttachText, signedIn bool, id string, idx string) *httptest.ResponseRecorder {
	t.Helper()
	mux := http.NewServeMux()
	a := humago.NewWithPrefix(mux, "/api/v1", huma.DefaultConfig("t", "1"))
	if signedIn {
		a.UseMiddleware(func(ctx huma.Context, next func(huma.Context)) {
			ctx = huma.WithContext(ctx, auth.WithSession(ctx.Context(), &auth.Session{User: db.User{ID: 7}}))
			next(ctx)
		})
	}
	registerAttachmentText(a, f, slog.New(slog.NewTextHandler(io.Discard, nil)))
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest("GET", "/api/v1/messages/"+id+"/attachments/"+idx+"/text", strings.NewReader("")))
	return w
}

func TestAttachmentTextIsServedAsDataAndCutAtTheCap(t *testing.T) {
	id := mailbox.EncodeID("INBOX", 7, 3)
	if w := attachTextServe(t, &fakeAttachText{}, false, id, "0"); w.Code != 401 {
		t.Fatalf("needs a session: %d", w.Code)
	}
	f := &fakeAttachText{info: search.AttachmentTextInfo{Filename: "terms.pdf", Mime: "application/pdf", Size: 10, Text: "Payment terms <script>alert(1)</script>", Source: "extract"}}
	w := attachTextServe(t, f, true, id, "0")
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"filename":"terms.pdf"`) || !strings.Contains(w.Body.String(), `"source":"extract"`) || w.Header().Get("Content-Type") != "application/json" {
		t.Fatalf("%d %s %s", w.Code, w.Header().Get("Content-Type"), w.Body)
	}
	f.info.Text = strings.Repeat("é", MaxAttachmentTextShown)
	w = attachTextServe(t, f, true, id, "0")
	if !strings.Contains(w.Body.String(), `"truncated":true`) || w.Body.Len() > 2*MaxAttachmentTextShown+1000 {
		t.Fatalf("cut: %d", w.Body.Len())
	}
	f.info = search.AttachmentTextInfo{Filename: "scan.png", Note: "waiting for OCR"}
	if w := attachTextServe(t, f, true, id, "0"); w.Code != 200 || !strings.Contains(w.Body.String(), "waiting for OCR") {
		t.Fatalf("a note says why: %d %s", w.Code, w.Body)
	}
	f.err = search.ErrNoAttachment
	if w := attachTextServe(t, f, true, id, "9"); w.Code != 404 {
		t.Fatalf("%d", w.Code)
	}
	f.cerr = search.ErrNotIndexed
	if w := attachTextServe(t, f, true, id, "0"); w.Code != 404 {
		t.Fatalf("%d", w.Code)
	}
}
