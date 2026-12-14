package tui

import (
	"testing"
	"time"
)

func TestSearchCacheAges(t *testing.T) {
	c := newSearchCache()
	k := cacheKey{srcDnf, "htop", false}
	c.put(k, []item{{name: "htop.x86_64"}})

	if items, fresh, ok := c.get(k); !ok || !fresh || len(items) != 1 {
		t.Fatalf("new entry: ok=%v fresh=%v items=%d", ok, fresh, len(items))
	}

	e := c.entries[k]
	e.at = time.Now().Add(-cacheFresh - time.Second)
	c.entries[k] = e
	if _, fresh, ok := c.get(k); !ok || fresh {
		t.Fatalf("stale entry: ok=%v fresh=%v, want usable but not fresh", ok, fresh)
	}

	e.at = time.Now().Add(-cacheMaxAge - time.Second)
	c.entries[k] = e
	if _, _, ok := c.get(k); ok {
		t.Fatal("expired entry still served")
	}
	if len(c.entries) != 0 {
		t.Fatal("expired entry not dropped")
	}
}

func TestSearchCacheEvictsOldest(t *testing.T) {
	c := newSearchCache()
	first := cacheKey{srcDnf, "q0", false}
	c.put(first, nil)
	e := c.entries[first]
	e.at = time.Now().Add(-time.Minute)
	c.entries[first] = e
	for i := 1; i <= cacheEntries; i++ {
		c.put(cacheKey{srcDnf, "q" + string(rune('a'+i%26)) + time.Duration(i).String(), false}, nil)
	}
	if len(c.entries) != cacheEntries {
		t.Fatalf("entries = %d, want %d", len(c.entries), cacheEntries)
	}
	if _, ok := c.entries[first]; ok {
		t.Fatal("oldest entry survived eviction")
	}
}

func TestSearchCacheAllFresh(t *testing.T) {
	c := newSearchCache()
	var off [numSources]bool
	for s := range numSources {
		off[s] = true
	}
	off[srcDnf], off[srcFlatpak] = false, false
	c.put(cacheKey{srcDnf, "gimp", false}, nil)
	if c.allFresh("gimp", false, off) {
		t.Fatal("allFresh with flatpak missing")
	}
	c.put(cacheKey{srcFlatpak, "gimp", false}, nil)
	if !c.allFresh("gimp", false, off) {
		t.Fatal("allFresh false with both sources cached")
	}
	if c.allFresh("gimp", true, off) {
		t.Fatal("a description search must not hit a name search's entry")
	}
}
