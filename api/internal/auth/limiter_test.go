// internal/auth/limiter_test.go
package auth

import (
	"fmt"
	"testing"
	"time"
)

func TestLimiter(t *testing.T) {
	type step struct {
		advance time.Duration
		fail    int // failures recorded after the advance
		reset   bool
		ip      string
		user    string
		allow   bool
		retry   time.Duration // exact wait when blocked
	}
	testCases := []struct {
		given, when, then string
		steps             []step
	}{
		{"4 failures", "a 5th attempt is checked", "it is allowed",
			[]step{{fail: 4, ip: "1.1.1.1", user: "alice", allow: true}}},
		{"5 failures", "the next attempt is checked", "blocked for 1 min",
			[]step{{fail: 5, ip: "1.1.1.1", user: "alice", allow: false, retry: time.Minute}}},
		{"a block that ran out", "the 6th and 7th failures follow", "the wait grows to 2 then 4 min",
			[]step{
				{fail: 5, ip: "1.1.1.1", user: "alice", allow: false, retry: time.Minute},
				{advance: time.Minute, fail: 1, ip: "1.1.1.1", user: "alice", allow: false, retry: 2 * time.Minute},
				{advance: 2 * time.Minute, fail: 1, ip: "1.1.1.1", user: "alice", allow: false, retry: 4 * time.Minute},
			}},
		{"many failures in the window", "the backoff would pass 15 min", "it is capped at 15 min",
			[]step{{fail: 12, ip: "1.1.1.1", user: "alice", allow: false, retry: 15 * time.Minute}}},
		{"5 failures for alice from one IP", "alice tries from another IP", "the username key still blocks",
			[]step{
				{fail: 5, ip: "1.1.1.1", user: "alice", allow: false, retry: time.Minute},
				{ip: "2.2.2.2", user: "alice", allow: false, retry: time.Minute},
			}},
		{"5 failures from one IP", "it tries another username", "the IP key still blocks",
			[]step{
				{fail: 5, ip: "1.1.1.1", user: "alice", allow: false, retry: time.Minute},
				{ip: "1.1.1.1", user: "bob", allow: false, retry: time.Minute},
			}},
		{"4 failures", "a login succeeds and 4 more fail", "still allowed (counters reset)",
			[]step{
				{fail: 4, ip: "1.1.1.1", user: "alice", allow: true},
				{reset: true, fail: 4, ip: "1.1.1.1", user: "alice", allow: true},
			}},
		{"4 old failures", "the 15 min window passes and 1 more fails", "allowed (old ones fell out)",
			[]step{
				{fail: 4, ip: "1.1.1.1", user: "alice", allow: true},
				{advance: 16 * time.Minute, fail: 1, ip: "1.1.1.1", user: "alice", allow: true},
			}},
		{"a username differing only in case", "it is checked", "it shares the key",
			[]step{
				{fail: 5, ip: "1.1.1.1", user: "alice", allow: false, retry: time.Minute},
				{ip: "3.3.3.3", user: "ALICE", allow: false, retry: time.Minute},
			}},
	}
	for _, tc := range testCases {
		t.Run(title(tc.given, tc.when, tc.then), func(t *testing.T) {
			c := newClock()
			l := NewLimiter(c.Now)
			for i, s := range tc.steps {
				c.Add(s.advance)
				if s.reset {
					l.Reset(s.ip, s.user)
				}
				for range s.fail {
					l.Fail(s.ip, s.user)
				}
				ok, retry := l.Allow(s.ip, s.user)
				if ok != s.allow || (!ok && retry != s.retry) {
					t.Fatalf("step %d: allow=%v retry=%v, want %v %v", i, ok, retry, s.allow, s.retry)
				}
			}
		})
	}
}

func TestLimiterBounds(t *testing.T) {
	testCases := []struct {
		given, when, then string
		run               func(t *testing.T, l *Limiter, c *clock)
	}{
		{"an idle key", "an hour passes and another key fails", "the idle key is evicted",
			func(t *testing.T, l *Limiter, c *clock) {
				l.Fail("1.1.1.1", "alice")
				c.Add(limitIdle + 2*time.Minute)
				l.Fail("9.9.9.9", "zed")
				if _, ok := l.keys["ip:1.1.1.1"]; ok {
					t.Fatal("idle key kept")
				}
				if len(l.keys) != 2 {
					t.Fatalf("keys = %d", len(l.keys))
				}
			}},
		{"a full table", "new keys keep arriving", "it never exceeds the cap",
			func(t *testing.T, l *Limiter, c *clock) {
				for i := range limitKeys/2 + 10 {
					c.Add(time.Millisecond)
					l.Fail(fmt.Sprintf("10.0.%d.%d", i/256, i%256), fmt.Sprintf("u%d", i))
				}
				if len(l.keys) > limitKeys {
					t.Fatalf("keys = %d, cap %d", len(l.keys), limitKeys)
				}
			}},
	}
	for _, tc := range testCases {
		t.Run(title(tc.given, tc.when, tc.then), func(t *testing.T) {
			c := newClock()
			tc.run(t, NewLimiter(c.Now), c)
		})
	}
}
