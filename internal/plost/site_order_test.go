package plost

import (
	"encoding/json"
	"testing"
)

func TestSiteOrderPersistsAndKeepsNewSites(t *testing.T) {
	x := newTestApp(t)
	x.setup(t)
	x.addSite(t, "first.example.com")
	x.addSite(t, "second.example.com")
	read := func() []Site {
		var result []struct {
			Site Site `json:"site"`
		}
		if err := json.Unmarshal(x.call(t, "GET", "/api/sites?fields=identity", nil, 200), &result); err != nil {
			t.Fatal(err)
		}
		sites := []Site{}
		for _, item := range result {
			sites = append(sites, item.Site)
		}
		return sites
	}
	original := read()
	x.call(t, "PUT", "/api/site-order", map[string]any{"ids": []int64{original[1].ID, original[0].ID}}, 200)
	if got := read(); got[0].ID != original[1].ID || got[1].ID != original[0].ID {
		t.Fatal("saved order not used")
	}
	x.addSite(t, "new.example.com")
	if got := read(); len(got) != 3 || got[0].ID != original[1].ID || got[2].Domain != "new.example.com" {
		t.Fatal("new site must append without losing saved order")
	}
	for _, ids := range [][]int64{{original[0].ID, original[0].ID}, {-1}, {999999}} {
		x.call(t, "PUT", "/api/site-order", map[string]any{"ids": ids}, 400)
	}
	if got := read(); got[0].ID != original[1].ID {
		t.Fatal("invalid order replaced previous order")
	}
}
