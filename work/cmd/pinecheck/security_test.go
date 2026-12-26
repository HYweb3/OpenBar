package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"candle/market"
)

func TestCheckSnippetLowerTFOffline(t *testing.T) {
	path := filepath.Join(t.TempDir(), "bars.json")
	data := `{"BTCUSDT 15":[{"T":0,"O":100,"C":102,"V":100},{"T":900000,"O":102,"C":99,"V":200},{"T":1800000,"O":99,"C":105,"V":300},{"T":2700000,"O":105,"C":101,"V":400}]}`
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	security, err := readSecurityBars(path)
	if err != nil {
		t.Fatal(err)
	}
	r := checkSnippet(`//@version=6
indicator("Intrabar volume")
volumes() => [close > open ? volume : 0.0, close < open ? volume : 0.0]
[up, down] = request.security_lower_tf(syminfo.tickerid, "15", volumes())
log.info(str.tostring(array.sum(up)) + "/" + str.tostring(array.sum(down)))
plot(array.size(up))
`, []market.Bar{{T: 0, O: 100, C: 101, V: 1000}}, 0, security)
	if r.compileErr != nil || r.runErr != nil || len(r.logs) != 1 || r.logs[0].Msg != "400/600" {
		t.Fatalf("offline lower-timeframe result: %s", r.format())
	}
}

func TestReadSecurityBars(t *testing.T) {
	security, err := readSecurityBars("")
	if err != nil || security != nil {
		t.Fatal("default check must have no data source")
	}
	for _, tc := range []struct {
		name, data string
	}{
		{"malformed", `{`},
		{"missing interval", `{"BTCUSDT":[]}`},
		{"invalid interval", `{"BTCUSDT invalid":[]}`},
		{"unordered", `{"BTCUSDT 15":[{"T":1},{"T":0}]}`},
		{"duplicate time", `{"BTCUSDT 15":[{"T":1},{"T":1}]}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "bars.json")
			if err := os.WriteFile(path, []byte(tc.data), 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := readSecurityBars(path); err == nil {
				t.Fatal("accepted invalid offline bars")
			}
		})
	}
	path := filepath.Join(t.TempDir(), "bars.json")
	if err := os.WriteFile(path, []byte(`{"BTCUSDT 15":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	security, err = readSecurityBars(path)
	if err != nil {
		t.Fatal(err)
	}
	if bars, err := security("BTCUSDT", "15"); err != nil || len(bars) != 0 {
		t.Fatalf("empty feed: %v, %v", bars, err)
	}
	if _, err := security("ETHUSDT", "15"); err == nil || !strings.Contains(err.Error(), "ETHUSDT 15") {
		t.Fatal("missing feed must report an error")
	}
}
