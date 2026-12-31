package web

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"couple-diary/internal/store"
)

const (
	reminderHour = 20       // menurut APP_TZ
	pushTTL      = 4 * 3600 // detik; perangkat yang baru online lewat tengah malam tidak perlu diingatkan
	pushAttempts = 3
)

var (
	errGone     = errors.New("push: langganan sudah mati")
	errPushBusy = errors.New("push: layanan sedang gagal")
	b64         = base64.RawURLEncoding
)

// pusher mengirim Web Push tanpa isi: teksnya tetap dan ada di sw.js, jadi tidak ada data
// diary yang lewat server Google, Apple, atau Mozilla.
type pusher struct {
	store  *store.Store
	key    *ecdsa.PrivateKey
	client *http.Client
	retry  time.Duration
}

func newPusher(st *store.Store) (*pusher, error) {
	fresh, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	raw, err := fresh.Bytes()
	if err != nil {
		return nil, err
	}
	// Kunci harus tetap: menggantinya membuat semua langganan lama ditolak.
	if raw, err = st.StateOrCreate(context.Background(), "vapid", raw); err != nil {
		return nil, err
	}
	key, err := ecdsa.ParseRawPrivateKey(elliptic.P256(), raw)
	if err != nil {
		return nil, err
	}
	return &pusher{store: st, key: key, retry: 10 * time.Second, client: &http.Client{
		Timeout:       15 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}, nil
}

func (p *pusher) publicKey() string {
	raw, _ := p.key.PublicKey.Bytes() // hanya gagal untuk kurva yang tidak didukung
	return b64.EncodeToString(raw)
}

// pushOrigin membatasi tujuan ke layanan push browser, supaya server tidak bisa disuruh
// menghubungi alamat sembarang.
func pushOrigin(endpoint string) (string, bool) {
	u, err := url.Parse(endpoint)
	if err != nil || len(endpoint) > 2000 || u.Scheme != "https" || u.User != nil || u.Port() != "" {
		return "", false
	}
	host := u.Hostname()
	ok := host == "fcm.googleapis.com" || host == "updates.push.services.mozilla.com" ||
		strings.HasSuffix(host, ".push.apple.com") || strings.HasSuffix(host, ".notify.windows.com")
	return "https://" + host, ok
}

// token membuat JWT VAPID (RFC 8292), bukti bahwa pengirimnya server ini.
func (p *pusher) token(audience, site string) (string, error) {
	claims, err := json.Marshal(map[string]any{"aud": audience, "exp": time.Now().Add(12 * time.Hour).Unix(), "sub": site})
	if err != nil {
		return "", err
	}
	unsigned := b64.EncodeToString([]byte(`{"typ":"JWT","alg":"ES256"}`)) + "." + b64.EncodeToString(claims)
	sum := sha256.Sum256([]byte(unsigned))
	r, s, err := ecdsa.Sign(rand.Reader, p.key, sum[:])
	if err != nil {
		return "", err
	}
	sig := make([]byte, 64)
	r.FillBytes(sig[:32])
	s.FillBytes(sig[32:])
	return unsigned + "." + b64.EncodeToString(sig), nil
}

func (p *pusher) sendOnce(ctx context.Context, sub store.Subscription) error {
	origin, ok := pushOrigin(sub.Endpoint)
	if !ok {
		return errGone
	}
	token, err := p.token(origin, sub.Site)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, "POST", sub.Endpoint, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "vapid t="+token+", k="+p.publicKey())
	req.Header.Set("TTL", fmt.Sprint(pushTTL))
	req.Header.Set("Urgency", "normal")
	res, err := p.client.Do(req)
	if err != nil {
		var u *url.Error
		if errors.As(err, &u) {
			err = u.Err // url.Error memuat endpoint, yang tidak boleh masuk log
		}
		return fmt.Errorf("%w: %w", errPushBusy, err)
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(res.Body, 200))
	switch {
	case res.StatusCode < 300:
		return nil
	case res.StatusCode == http.StatusNotFound || res.StatusCode == http.StatusGone:
		return errGone
	case res.StatusCode == http.StatusTooManyRequests || res.StatusCode >= 500:
		return fmt.Errorf("%w: status %d", errPushBusy, res.StatusCode)
	}
	return fmt.Errorf("push: status %d: %s", res.StatusCode, body)
}

// send mengirim ke semua langganan dan mengembalikan jumlah yang diterima layanan push.
func (p *pusher) send(ctx context.Context, subs []store.Subscription, attempts int) (sent int) {
	for _, sub := range subs {
		var err error
		for i := range attempts {
			if i > 0 {
				select {
				case <-ctx.Done():
					return sent
				case <-time.After(p.retry):
				}
			}
			if err = p.sendOnce(ctx, sub); !errors.Is(err, errPushBusy) {
				break
			}
		}
		if err == nil {
			sent++
			continue
		}
		origin, _ := pushOrigin(sub.Endpoint)
		slog.Warn("push gagal", "layanan", origin, "err", err)
		if errors.Is(err, errGone) {
			if err := p.store.DropSubscription(ctx, sub.Endpoint); err != nil {
				slog.Error("hapus langganan push", "err", err)
			}
		}
	}
	return sent
}

// remind mengirim pengingat harian bila sudah waktunya. Tanggalnya dicatat dulu di database,
// jadi restart pada jam itu tidak mengirim dua kali, dan restart sebentar tidak melewatkannya.
func (p *pusher) remind(ctx context.Context, now time.Time) error {
	if now.Hour() != reminderHour {
		return nil
	}
	due, err := p.store.ClaimState(ctx, "reminded", now.Format(dateLayout))
	if err != nil || !due {
		return err
	}
	subs, err := p.store.Subscriptions(ctx, 0)
	if err != nil {
		return err
	}
	slog.Info("pengingat harian", "perangkat", len(subs), "terkirim", p.send(ctx, subs, pushAttempts))
	return nil
}

// RunSchedule mengirim pengingat dan mencatat pengeluaran rutin sampai ctx selesai.
func (s *Server) RunSchedule(ctx context.Context) {
	tick := time.NewTicker(20 * time.Second)
	defer tick.Stop()
	for {
		if n, err := s.store.PostRecurring(ctx, s.today()); err != nil && ctx.Err() == nil {
			slog.Error("pengeluaran rutin", "err", err)
		} else if n > 0 {
			slog.Info("pengeluaran rutin", "dicatat", n)
		}
		if err := s.push.remind(ctx, time.Now().In(s.cfg.Location)); err != nil && ctx.Err() == nil {
			slog.Error("pengingat harian", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

func (s *Server) subscribe(w http.ResponseWriter, r *http.Request, u store.User) {
	endpoint := r.FormValue("endpoint")
	if _, ok := pushOrigin(endpoint); !ok {
		s.reject(w, r, http.StatusUnprocessableEntity, "Layanan notifikasi browser ini belum didukung.")
		return
	}
	if err := s.store.SaveSubscription(r.Context(), u.ID, store.Subscription{Endpoint: endpoint, Site: "https://" + r.Host}); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) unsubscribe(w http.ResponseWriter, r *http.Request, u store.User) {
	if err := s.store.DeleteSubscription(r.Context(), u.ID, r.FormValue("endpoint")); err != nil {
		s.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) testPush(w http.ResponseWriter, r *http.Request, u store.User) {
	if !s.limiter.allow("push:"+u.Username, 5, 10*time.Minute) {
		s.reject(w, r, http.StatusTooManyRequests, "Terlalu sering. Coba lagi dalam 10 menit.")
		return
	}
	subs, err := s.store.Subscriptions(r.Context(), u.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if s.push.send(r.Context(), subs, 1) == 0 {
		s.reject(w, r, http.StatusBadGateway, "Notifikasi belum terkirim. Matikan lalu aktifkan lagi pengingatnya.")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
