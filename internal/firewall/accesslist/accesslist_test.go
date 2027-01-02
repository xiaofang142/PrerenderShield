package accesslist

import (
	"testing"
	"time"
)

func TestMatchDimensions(t *testing.T) {
	groups := IndexGroups([]Group{{Name: "office", Entries: []string{"10.8.0.0/16"}}})
	ri := RequestInfo{
		ClientIP: "10.8.1.5", RawURL: "/admin/users?x=1", Path: "/admin/users",
		JA4: "t13d1516h2_8daaf6152771_b0da82dd1658", ASN: "13335", Country: "CN", Group: groups,
	}
	cases := []struct {
		entry string
		want  bool
	}{
		{"10.8.1.5", true},
		{"10.8.0.0/16", true},
		{"10.9.0.1", false},
		{"group:office", true},
		{"group:search_engines", false},
		{"url:/admin/*", true},
		{"url:/login", false},
		{"ja4:t13d1516h2", true},
		{"ja4:t12d", false},
		{"asn:13335", true},
		{"asn:4134", false},
		{"country:cn", true},
		{"country:US", false},
		{"", false},
	}
	for _, c := range cases {
		got, _ := Match(c.entry, ri)
		if got != c.want {
			t.Errorf("Match(%q)=%v want %v", c.entry, got, c.want)
		}
	}
}

func TestStores(t *testing.T) {
	st := NewMemoryStore()
	groups := []Group{{Name: "office", Entries: []string{"10.0.0.1"}}}
	if err := st.Save("s1", groups); err != nil {
		t.Fatal(err)
	}
	list, _ := st.List("s1")
	if len(list) != 1 || list[0].Name != "office" {
		t.Fatalf("unexpected list: %+v", list)
	}
	if len(BuiltinGroups()) == 0 || BuiltinGroups()[0].Name != "search_engines" {
		t.Fatal("builtin group missing")
	}
	_ = time.Now()
}
