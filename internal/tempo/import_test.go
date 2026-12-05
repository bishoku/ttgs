package tempo

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"ttgs/internal/model"
	"ttgs/internal/store"
)

func TestImportFragmentedOTelNDJSONAndSQLRedaction(t *testing.T) {
	dir := t.TempDir()
	inPath := filepath.Join(dir, "otel-export.ndjson")
	tid1 := "00000000000000000000000000000101"
	tid2 := "00000000000000000000000000000102"
	lines := []string{
		`{"resourceSpans":[{"resource":{"attributes":[{"key":"service.name","value":{"stringValue":"gateway"}},{"key":"service.namespace","value":{"stringValue":"shop"}},{"key":"deployment.environment.name","value":{"stringValue":"prod"}}]},"scopeSpans":[{"spans":[{"traceId":"` + tid1 + `","spanId":"0000000000000001","name":"GET /pay?token=secret","kind":2,"startTimeUnixNano":"1764547200000000000","endTimeUnixNano":"1764547200100000000","attributes":[{"key":"http.route","value":{"stringValue":"/pay?secret=1"}},{"key":"http.url","value":{"stringValue":"https://internal/pay?auth=xyz"}}]}]}]}]}`,
		`{"resourceSpans":[{"resource":{"attributes":[{"key":"service.name","value":{"stringValue":"orders"}},{"key":"service.namespace","value":{"stringValue":"shop"}},{"key":"deployment.environment.name","value":{"stringValue":"prod"}}]},"scopeSpans":[{"spans":[{"traceId":"` + tid2 + `","spanId":"000000000000000a","name":"GET /health","kind":2,"startTimeUnixNano":"1764547201000000000","endTimeUnixNano":"1764547201020000000"}]}]}]}`,
		`{"resourceSpans":[{"resource":{"attributes":[{"key":"service.name","value":{"stringValue":"orders"}},{"key":"service.namespace","value":{"stringValue":"shop"}},{"key":"deployment.environment.name","value":{"stringValue":"prod"}}]},"scopeSpans":[{"spans":[{"traceId":"` + tid1 + `","spanId":"0000000000000002","parentSpanId":"0000000000000001","name":"SELECT * FROM users WHERE pin='1234'","kind":3,"startTimeUnixNano":"1764547200010000000","endTimeUnixNano":"1764547200050000000","attributes":[{"key":"db.system.name","value":{"stringValue":"oracle"}},{"key":"db.namespace","value":{"stringValue":"orders-main"}},{"key":"db.statement","value":{"stringValue":"SELECT * FROM users WHERE pin='1234'"}}]}]}]}]}`,
	}
	if err := os.WriteFile(inPath, []byte(strings.Join(lines, "\n")), 0600); err != nil {
		t.Fatal(err)
	}
	outDir := filepath.Join(dir, "snapshot")
	m, err := ImportSnapshot(context.Background(), outDir, []string{inPath}, "tenant-a", Spec{SourceType: "import"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Entries) != 2 || m.Spec.Start != 1764547200 || m.Spec.End != 1764547202 {
		t.Fatalf("unexpected manifest: %+v", m)
	}
	var tr model.Trace
	if err := store.Read(filepath.Join(outDir, "traces", tid1+".json.gz"), &tr); err != nil {
		t.Fatal(err)
	}
	if len(tr.Batches) != 2 {
		t.Fatalf("expected 2 merged batches for %s, got %d", tid1, len(tr.Batches))
	}
	rawBytes, _ := os.ReadFile(filepath.Join(outDir, "traces", tid1+".json.gz"))
	gz, _ := gzip.NewReader(bytes.NewReader(rawBytes))
	var plain bytes.Buffer
	_, _ = plain.ReadFrom(gz)
	gz.Close()
	text := plain.String()
	for _, forbidden := range []string{"1234", "db.statement", "http.url", "auth=xyz", "secret=1"} {
		if strings.Contains(text, forbidden) {
			t.Fatalf("sensitive string %q leaked into stored trace: %s", forbidden, text)
		}
	}
}

func TestImportArchivesAndJaegerJSON(t *testing.T) {
	dir := t.TempDir()
	jaegerJSON := `{"data":[{"traceID":"00000000000000000000000000000201","processes":{"p1":{"serviceName":"gateway","tags":[{"key":"deployment.environment","type":"string","value":"prod"}]},"p2":{"serviceName":"orders","tags":[{"key":"deployment.environment","type":"string","value":"prod"}]}},"spans":[{"traceID":"00000000000000000000000000000201","spanID":"0000000000000011","operationName":"/checkout","startTime":1764547200000000,"duration":50000,"processID":"p1","tags":[{"key":"span.kind","type":"string","value":"server"}]},{"traceID":"00000000000000000000000000000201","spanID":"0000000000000012","operationName":"SELECT 1","startTime":1764547200010000,"duration":20000,"processID":"p2","references":[{"refType":"CHILD_OF","traceID":"00000000000000000000000000000201","spanID":"0000000000000011"}],"tags":[{"key":"span.kind","type":"string","value":"client"},{"key":"db.system","type":"string","value":"postgresql"},{"key":"db.name","type":"string","value":"orders-db"}]}]}]}`

	// Write .tar.gz containing Jaeger JSON
	tgzPath := filepath.Join(dir, "jaeger.tar.gz")
	tf, err := os.Create(tgzPath)
	if err != nil {
		t.Fatal(err)
	}
	gw := gzip.NewWriter(tf)
	tw := tar.NewWriter(gw)
	_ = tw.WriteHeader(&tar.Header{Name: "trace.json", Mode: 0600, Size: int64(len(jaegerJSON))})
	_, _ = tw.Write([]byte(jaegerJSON))
	tw.Close()
	gw.Close()
	tf.Close()

	// Write .zip containing OTLP JSON array
	otlpArray := `[{"resourceSpans":[{"resource":{"attributes":[{"key":"service.name","value":{"stringValue":"catalog"}}]},"scopeSpans":[{"spans":[{"traceId":"00000000000000000000000000000202","spanId":"0000000000000021","name":"GET /items","kind":2,"startTimeUnixNano":"1764547205000000000","endTimeUnixNano":"1764547205040000000"}]}]}]}]`
	zipPath := filepath.Join(dir, "otlp.zip")
	zf, err := os.Create(zipPath)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(zf)
	w, _ := zw.Create("traces.json")
	_, _ = w.Write([]byte(otlpArray))
	zw.Close()
	zf.Close()

	outDir := filepath.Join(dir, "out")
	m, err := ImportSnapshot(context.Background(), outDir, []string{tgzPath, zipPath}, "", Spec{SourceType: "import"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Entries) != 2 {
		t.Fatalf("expected 2 traces from tar.gz + zip, got %d", len(m.Entries))
	}
}
