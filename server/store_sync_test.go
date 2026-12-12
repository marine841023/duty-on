package main

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"sort"
	"testing"
	"time"
)

func TestLegacyConfigAtomicMigration(t *testing.T) {
	for _, guarded := range []bool{false, true} {
		t.Run(fmt.Sprintf("guarded=%t", guarded), func(t *testing.T) {
			dir := t.TempDir()
			reopen := func() *Store {
				s, err := OpenStore(dir)
				if err != nil {
					t.Fatal(err)
				}
				return s
			}
			s := reopen()
			uid := "alice"
			if err := os.MkdirAll(s.userDir(uid), 0755); err != nil {
				t.Fatal(err)
			}
			old := []byte("{\n  \"language\": \"zh\"\n}")
			oldRev := configRev(old)
			if err := os.WriteFile(s.userConfigPath(uid), old, 0600); err != nil {
				t.Fatal(err)
			}
			put := func(lang, match string) (string, error) {
				return s.SaveConfig(uid, map[string]any{"language": lang, "cloudToken": "not synced"}, match)
			}
			check := func(lang, rev string) {
				t.Helper()
				cfg, got, err := s.LoadConfig(uid)
				if err != nil || got != rev || cfg["language"] != lang || len(cfg) != 1 {
					t.Fatalf("load: %v %s %v", cfg, got, err)
				}
			}
			if guarded {
				if err := os.WriteFile(s.userConfigPath(uid)+".guard", []byte(oldRev), 0600); err != nil {
					t.Fatal(err)
				}
				if _, err := put("en", ""); !errors.Is(err, errConfigConflict) {
					t.Fatal(err)
				}
			} else {
				var err error
				oldRev, err = put("fr", "")
				if err != nil {
					t.Fatal(err)
				}
			}
			lang := "fr"
			if guarded {
				lang = "zh"
			}
			check(lang, oldRev)
			// Inject an atomic commit failure before rename; the only authoritative state
			// must still be the old one, including its protection, after reopening.
			fail := errors.New("commit failed")
			if _, err := s.saveConfig(uid, map[string]any{"language": "en"}, oldRev, func(string, []byte) error { return fail }); !errors.Is(err, fail) {
				t.Fatal(err)
			}
			s = reopen()
			check(lang, oldRev)
			_, guard, err := s.readConfig(uid)
			if err != nil || guard != guarded {
				t.Fatalf("old guard: %t %v", guard, err)
			}
			rev, err := put("en", oldRev)
			if err != nil {
				t.Fatal(err)
			}
			s = reopen()
			check("en", rev)
			if got, err := put("en", ""); err != nil || got != rev {
				t.Fatal(got, err)
			}
			for _, match := range []string{"", oldRev} {
				if got, err := put("de", match); !errors.Is(err, errConfigConflict) || got != rev {
					t.Fatal(got, err)
				}
			}
			if _, err := s.saveConfig(uid, map[string]any{"language": "de"}, rev, func(string, []byte) error { return fail }); !errors.Is(err, fail) {
				t.Fatal(err)
			}
			s = reopen()
			check("en", rev)
			if _, err := put("de", ""); !errors.Is(err, errConfigConflict) {
				t.Fatal(err)
			}
		})
	}
}

func TestUnreadableLegacyGuardFailsClosed(t *testing.T) {
	s, err := OpenStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.SaveConfig("u", map[string]any{"language": "en"}, ""); err != nil {
		t.Fatal(err)
	}
	p := s.userConfigPath("u")
	before, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Mkdir(p+".guard", 0700); err != nil {
		t.Fatal(err)
	}
	if _, err = s.SaveConfig("u", map[string]any{}, ""); err == nil {
		t.Fatal("ignored unreadable guard")
	}
	after, err := os.ReadFile(p)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatal("changed old config", err)
	}
}

func TestAssetLockDoesNotBlockOtherUserOrAuth(t *testing.T) {
	s, err := OpenStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	token, err := s.IssueToken("alice")
	if err != nil {
		t.Fatal(err)
	}
	if err = s.WriteFile("alice", "animations/test.gif", []byte("a")); err != nil {
		t.Fatal(err)
	}
	hashing, release, finished := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	go func() {
		_, err := s.manifest("alice", func(path string) (string, error) {
			close(hashing)
			<-release
			return sha256File(path)
		})
		finished <- err
	}()
	defer func() {
		close(release)
		if err := <-finished; err != nil {
			t.Error(err)
		}
	}()
	select {
	case <-hashing:
	case <-time.After(3 * time.Second):
		t.Fatal("manifest did not reach hash")
	}
	done := make(chan error, 1)
	go func() {
		if uid, ok := s.CheckToken(token); !ok || uid != "alice" {
			done <- errors.New("token rejected")
			return
		}
		_, err := s.Manifest("bob")
		done <- err
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("unrelated request blocked")
	}
}

func TestConcurrentConditionalFileWrites(t *testing.T) {
	s, err := OpenStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	start := make(chan struct{})
	done := make(chan error, 2)
	for _, v := range []string{"a", "b"} {
		go func(v string) { <-start; done <- s.WriteFileConditional("u", "animations/a.gif", []byte(v), "", true) }(v)
	}
	close(start)
	a, b := <-done, <-done
	if !(a == nil && errors.Is(b, errConflict) || b == nil && errors.Is(a, errConflict)) {
		t.Fatalf("expected one successful write and one conflict: %v, %v", a, b)
	}
}

func TestManifestAndOtherAccountLatency(t *testing.T) {
	a, h := testApp(t)
	alice, bob := account(t, h, "alice"), account(t, h, "bob")
	uid, _ := a.store.CheckToken(alice)
	data := make([]byte, 1<<20)
	for i := 0; i < 8; i++ {
		if err := a.store.WriteFile(uid, fmt.Sprintf("animations/%d.gif", i), data); err != nil {
			t.Fatal(err)
		}
	}
	type result struct {
		lat []time.Duration
		err error
	}
	sample := func(path, token string, n int, ch chan result) {
		lat := make([]time.Duration, 0, n)
		for i := 0; i < n; i++ {
			start := time.Now()
			r := call(h, "GET", path, token, nil)
			lat = append(lat, time.Since(start))
			if r.Code != 200 {
				ch <- result{nil, fmt.Errorf("%s: %d", path, r.Code)}
				return
			}
		}
		sort.Slice(lat, func(i, j int) bool { return lat[i] < lat[j] })
		ch <- result{lat, nil}
	}
	manifests, configs := make(chan result, 1), make(chan result, 1)
	go sample("/api/sync/manifest", alice, 20, manifests)
	go sample("/api/sync/config", bob, 200, configs)
	for name, ch := range map[string]chan result{"manifest": manifests, "other account GET config": configs} {
		r := <-ch
		if r.err != nil {
			t.Fatal(r.err)
		}
		t.Logf("%s n=%d p95=%s", name, len(r.lat), r.lat[(len(r.lat)*95+99)/100-1])
	}
}
