package web

import (
	"context"
	"crypto/ecdsa"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"couple-diary/internal/store"
)

type pushService func(*http.Request) int

func (f pushService) RoundTrip(r *http.Request) (*http.Response, error) {
	return &http.Response{StatusCode: f(r), Body: io.NopCloser(strings.NewReader("")), Header: http.Header{}, Request: r}, nil
}

func TestReminder(t *testing.T) {
	a := newApp(t, Config{})
	ctx := context.Background()
	ana := a.user("ana")
	p, err := newPusher(a.store)
	if err != nil {
		t.Fatal(err)
	}
	if again, _ := newPusher(a.store); again.publicKey() != p.publicKey() {
		t.Fatal("kunci VAPID berubah setelah restart")
	}
	p.retry = 0

	for _, path := range []string{"hidup", "mati", "sibuk"} {
		if status, _ := ana.post("/push/subscribe", url.Values{"endpoint": {"https://fcm.googleapis.com/" + path}}); status != 204 {
			t.Fatalf("subscribe: status %d", status)
		}
	}
	hits := map[string]int{}
	p.client.Transport = pushService(func(r *http.Request) int {
		hits[r.URL.Path]++
		checkVAPID(t, p, r)
		return map[string]int{"/hidup": 201, "/mati": 410, "/sibuk": 503}[r.URL.Path]
	})

	at := func(day, hour int) {
		t.Helper()
		if err := p.remind(ctx, time.Date(2026, 12, day, hour, 0, 5, 0, time.FixedZone("WIB", 7*3600))); err != nil {
			t.Fatal(err)
		}
	}
	at(30, 19)
	if len(hits) != 0 {
		t.Error("pengingat terkirim sebelum pukul 20")
	}
	at(30, 20)
	at(30, 20) // tick berikutnya atau restart pada jam yang sama
	if hits["/hidup"] != 1 || hits["/mati"] != 1 || hits["/sibuk"] != pushAttempts {
		t.Errorf("jumlah pengiriman: %v", hits)
	}
	at(30, 21)
	at(31, 20)
	if hits["/hidup"] != 2 || hits["/mati"] != 1 {
		t.Errorf("hari berikutnya, langganan mati harus sudah dibuang: %v", hits)
	}
}

func checkVAPID(t *testing.T, p *pusher, r *http.Request) {
	t.Helper()
	var token, key string
	if _, err := fmt.Sscanf(r.Header.Get("Authorization"), "vapid t=%s k=%s", &token, &key); err != nil {
		t.Fatal(err)
	}
	parts := strings.Split(strings.TrimSuffix(token, ","), ".")
	sig, _ := b64.DecodeString(parts[2])
	sum := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if len(sig) != 64 || !ecdsa.Verify(&p.key.PublicKey, sum[:], new(big.Int).SetBytes(sig[:32]), new(big.Int).SetBytes(sig[32:])) {
		t.Error("tanda tangan VAPID tidak valid")
	}
	var claims struct {
		Aud, Sub string
		Exp      int64
	}
	raw, _ := b64.DecodeString(parts[1])
	if err := json.Unmarshal(raw, &claims); err != nil || claims.Aud != "https://fcm.googleapis.com" || !strings.HasPrefix(claims.Sub, "https://") ||
		time.Until(time.Unix(claims.Exp, 0)) > 24*time.Hour || key != p.publicKey() || r.Header.Get("TTL") == "" {
		t.Errorf("klaim VAPID salah: %+v, %v", claims, err)
	}
}

func TestPushEndpoints(t *testing.T) {
	a := newApp(t, Config{})
	ana, budi := a.user("ana"), a.user("budi")
	for _, bad := range []string{"", "http://fcm.googleapis.com/x", "https://127.0.0.1/x", "https://fcm.googleapis.com.jahat.example/x",
		"https://fcm.googleapis.com:8443/x", "https://jahat@fcm.googleapis.com/x", "https://push.apple.com.example/x"} {
		if status, _ := ana.post("/push/subscribe", url.Values{"endpoint": {bad}}); status != 422 {
			t.Errorf("endpoint %q: status %d, harusnya 422", bad, status)
		}
	}
	form := url.Values{"endpoint": {"https://web.push.apple.com/abc"}}
	ana.post("/push/subscribe", form)
	budi.post("/push/unsubscribe", form)
	count := func(id int64) int {
		subs, err := a.store.Subscriptions(context.Background(), id)
		if err != nil {
			t.Fatal(err)
		}
		return len(subs)
	}
	if count(ana.id) != 1 {
		t.Error("orang lain bisa mematikan pengingat")
	}
	ana.post("/push/unsubscribe", form)
	if count(ana.id) != 0 {
		t.Error("pengingat tidak bisa dimatikan")
	}
	for i := range 15 {
		a.store.SaveSubscription(context.Background(), ana.id, store.Subscription{Endpoint: fmt.Sprint(i), Site: "x"})
	}
	if n := count(ana.id); n != 10 {
		t.Errorf("jumlah perangkat = %d, harusnya dibatasi 10", n)
	}
}
