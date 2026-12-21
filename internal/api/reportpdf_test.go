package api

import (
	"bytes"
	"compress/zlib"
	"io"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"
)

func TestReportPDF(t *testing.T) {
	e := newEnv(t, "api_report_pdf")
	mail := &fakeMailer{}
	e.eng.Mail = mail
	ws := e.workspace("Site", "site")
	day := time.Now().UTC().Add(-24 * time.Hour).Truncate(24 * time.Hour)
	for n, name := range []string{"fridge-1", "fridge-2 (dock)"} {
		_, tok := e.device(ws, name, map[string]string{"kind": "cold"}, "")
		dev := e.as("Device " + tok)
		var batch []map[string]any
		for h := range 24 {
			batch = append(batch, map[string]any{"ts": day.Add(time.Duration(h)*time.Hour + 10*time.Minute).UnixMilli(),
				"values": map[string]any{"temperature": 4 + float64(n) + float64(h%6)/2, "door": h%5 == 0, "state": "ok"}})
		}
		dev.must(202, "POST", "/api/v1/ingest", batch)
	}
	e.root.must(400, "POST", "/api/v1/workspaces/"+ws+"/reports", map[string]any{"name": "r", "spec": map[string]any{"period": "day", "format": "docx", "recipients": []string{"a@example.com"}}})
	id := e.root.must(201, "POST", "/api/v1/workspaces/"+ws+"/reports", map[string]any{"name": "Cold chain – daily", "spec": map[string]any{
		"labels": map[string]string{"kind": "cold"}, "period": "day", "format": "both", "recipients": []string{"ops@example.com"},
	}})["id"].(string)

	code, doc := e.root.raw("GET", "/api/v1/reports/"+id+"/pdf", "")
	if code != 200 || !strings.HasPrefix(doc, "%PDF-1.4") || !strings.HasSuffix(doc, "%%EOF\n") {
		t.Fatalf("pdf: %d %.40q", code, doc)
	}
	text := pdfText(t, []byte(doc))
	for _, want := range []string{"Cold chain \\226 daily", "fridge-1", "fridge-2 \\(dock\\)", "temperature", "Charts"} {
		if !strings.Contains(text, want) {
			t.Fatalf("pdf text lacks %q", want)
		}
	}
	if os.Getenv("SIGNALSMESH_KEEP_PDF") != "" {
		_ = os.WriteFile(os.Getenv("SIGNALSMESH_KEEP_PDF"), []byte(doc), 0o644)
	}

	e.root.must(204, "POST", "/api/v1/reports/"+id+"/send", nil)
	mail.mu.Lock()
	defer mail.mu.Unlock()
	at := mail.sent[0].Attachments
	if len(at) != 2 || !strings.HasSuffix(at[0].Name, ".csv") || at[1].ContentType != "application/pdf" || !bytes.HasPrefix(at[1].Data, []byte("%PDF")) {
		t.Fatalf("attachments: %d %v", len(at), at[0].Name)
	}
}

// pdfText inflates every content stream of a PDF.
func pdfText(t *testing.T, doc []byte) string {
	t.Helper()
	var out strings.Builder
	re := regexp.MustCompile(`(?s)stream\n(.*?)\nendstream`)
	for _, m := range re.FindAllSubmatch(doc, -1) {
		zr, err := zlib.NewReader(bytes.NewReader(m[1]))
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(zr)
		out.Write(b)
	}
	return out.String()
}
