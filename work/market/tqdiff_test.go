package market

import (
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"math"
	"testing"
)

func TestTqQuotePatchReplacesAndDeletes(t *testing.T) {
	book := make(tqObject)
	apply := func(body string) {
		t.Helper()
		var patch tqObject
		if err := jsonv2.Unmarshal([]byte(body), &patch, json.DefaultOptionsV1()); err != nil {
			t.Fatal(err)
		}
		mergeDiff(book, patch)
	}
	apply(`{"quotes":{"gold":{"last_price":550.5,"pre_close":548}}}`)
	apply(`{"quotes":{"gold":{"last_price":"-"}}}`)
	gold := tqAt(book, "quotes", "gold")
	if !math.IsNaN(num(gold["last_price"])) || num(gold["pre_close"]) != 548 {
		t.Fatal("partial patch lost previous close or kept a stale price")
	}
	apply(`{"quotes":{"gold":null}}`)
	if _, exists := tqAt(book, "quotes")["gold"]; exists {
		t.Fatal("deleted quote still present")
	}
	apply(`{"quotes":{"gold":{"last_price":551}}}`)
	gold = tqAt(book, "quotes", "gold")
	if num(gold["last_price"]) != 551 || !math.IsNaN(num(gold["pre_close"])) {
		t.Fatal("recreated quote inherited its old fields")
	}
}
