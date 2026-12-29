package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestAPIDrawingDocumentationExamples(t *testing.T) {
	blocks := regexp.MustCompile("(?s)```json\\s*\\n(.*?)\\n```")
	for _, file := range []string{"agent-drawing.md", "agent-drawing.zh-CN.md"} {
		data, err := os.ReadFile(filepath.Join("..", "docs", file))
		if err != nil {
			t.Fatal(err)
		}
		examples := blocks.FindAllSubmatch(data, -1)
		if len(examples) == 0 {
			t.Fatalf("no drawing examples in %s", file)
		}
		for i, example := range examples {
			t.Run(fmt.Sprintf("%s/%d", file, i), func(t *testing.T) {
				a := testApp()
				tt := newTester(a, true)
				req := httptest.NewRequest(http.MethodPost, "/api/drawing", strings.NewReader(string(example[1])))
				req.Header.Set("Content-Type", "application/json")
				res := httptest.NewRecorder()
				a.handleAPIDrawing(res, req)
				if res.Code != http.StatusOK {
					t.Fatalf("documented request failed: %d %s", res.Code, res.Body.String())
				}
				var out struct {
					OK   bool
					ID   int64
					Kind string
				}
				if err := json.Unmarshal(res.Body.Bytes(), &out); err != nil {
					t.Fatal(err)
				}
				if !out.OK || out.ID == 0 || len(drawings(a)) != 1 || drawings(a)[0].ID != out.ID || drawings(a)[0].Kind != out.Kind {
					t.Fatalf("documented request did not save its drawing: %s", res.Body.String())
				}
				tt.Frame()
			})
		}
	}
}
