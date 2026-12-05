// Package auth keeps sign-in sessions and says who a request acts as. How
// someone signs in is up to the program: the desktop app signs every
// browser in as its one account (web.DesktopDeps), and a site for many
// people can add sign-in providers as a web extension.
package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/marcrleonard/stickerbed/database/dbq"
)

const (
	// SessionCookie is the name of the cookie that carries the session token.
	SessionCookie = "sb_session"
	sessionTTL    = 30 * 24 * time.Hour
	// lastSeenEvery is how often a person's last-seen time is written.
	lastSeenEvery = time.Hour
)

// ErrDisabled means the account has been disabled, so it can't sign in.
var ErrDisabled = errors.New("account disabled")

// Sessions stores sign-in sessions in Postgres. The cookie holds a random
// token; the database holds only its SHA-256 hash.
type Sessions struct {
	q      *dbq.Queries
	secure bool
}

func NewSessions(db *pgxpool.Pool, secureCookies bool) *Sessions {
	return &Sessions{q: dbq.New(db), secure: secureCookies}
}

// Start creates a session for the user and sets the cookie. Any session the
// request already carried is ended first. Every way of signing in ends
// here, so a disabled account is refused here, with ErrDisabled.
func (s *Sessions) Start(ctx context.Context, w http.ResponseWriter, r *http.Request, userID int64) error {
	s.end(ctx, r)
	token := NewToken()
	hash := sha256.Sum256([]byte(token))
	expires := time.Now().Add(sessionTTL)
	n, err := s.q.CreateSession(ctx, dbq.CreateSessionParams{TokenHash: hash[:], UserID: userID, ExpiresAt: expires})
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrDisabled
	}
	// Expired rows are only ever read to be ignored, so tidy them here
	// rather than running a separate job.
	_ = s.q.DeleteExpiredSessions(ctx)
	http.SetCookie(w, &http.Cookie{
		Name:     SessionCookie,
		Value:    token,
		Path:     "/",
		Expires:  expires,
		MaxAge:   int(sessionTTL.Seconds()),
		HttpOnly: true,
		Secure:   s.secure,
		SameSite: http.SameSiteLaxMode,
	})
	return nil
}

// End deletes the request's session and clears the cookie.
func (s *Sessions) End(ctx context.Context, w http.ResponseWriter, r *http.Request) {
	s.end(ctx, r)
	http.SetCookie(w, &http.Cookie{
		Name: SessionCookie, Value: "", Path: "/", MaxAge: -1,
		HttpOnly: true, Secure: s.secure, SameSite: http.SameSiteLaxMode,
	})
}

func (s *Sessions) end(ctx context.Context, r *http.Request) {
	if hash, ok := s.TokenHash(r); ok {
		_ = s.q.DeleteSession(ctx, hash)
	}
}

// Token is the request's session token, for a flow that must find the
// session again from somewhere other than its cookie (UserForToken).
func (s *Sessions) Token(r *http.Request) (string, bool) {
	c, err := r.Cookie(SessionCookie)
	if err != nil || c.Value == "" {
		return "", false
	}
	return c.Value, true
}

// UserForToken returns the user a session token belongs to, if the session
// is still current.
func (s *Sessions) UserForToken(ctx context.Context, token string) (int64, bool, error) {
	if token == "" {
		return 0, false, nil
	}
	hash := sha256.Sum256([]byte(token))
	id, err := s.q.SessionUser(ctx, hash[:])
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	return id, true, nil
}

// TokenHash is the SHA-256 hash of the request's session token, the key of
// its row in the sessions table, for code that keeps more on a session.
func (s *Sessions) TokenHash(r *http.Request) ([]byte, bool) {
	token, ok := s.Token(r)
	if !ok {
		return nil, false
	}
	hash := sha256.Sum256([]byte(token))
	return hash[:], true
}

// Middleware puts the request's account on its context when it carries a
// current session. It also notes when the person was last seen, at most
// once an hour.
func (s *Sessions) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hash, ok := s.TokenHash(r)
		if !ok {
			next.ServeHTTP(w, r)
			return
		}
		row, err := s.q.CurrentSession(r.Context(), hash)
		if errors.Is(err, pgx.ErrNoRows) {
			next.ServeHTTP(w, r)
			return
		}
		if err != nil {
			slog.Error("read session", "err", err)
			http.Error(w, "Something went wrong. Try again.", http.StatusInternalServerError)
			return
		}
		if row.LastSeenAt == nil || time.Since(*row.LastSeenAt) >= lastSeenEvery {
			if err := s.q.TouchLastSeen(r.Context(), row.UserID); err != nil {
				slog.Warn("note last seen", "user", row.UserID, "err", err)
			}
		}
		next.ServeHTTP(w, r.WithContext(WithUserID(r.Context(), row.UserID)))
	})
}

type userKey struct{}

// WithUserID makes the request act as the account id, replacing any it
// had. An extension's middleware can use it, for example to let someone
// look at the site as another person.
func WithUserID(ctx context.Context, id int64) context.Context {
	return context.WithValue(ctx, userKey{}, id)
}

// UserID returns the account the request acts as, if it is signed in.
func UserID(ctx context.Context) (int64, bool) {
	id, ok := ctx.Value(userKey{}).(int64)
	return id, ok
}

// ClientIP returns a function that finds the address a request came from.
// Behind Fly's proxy it is the Fly-Client-IP header; otherwise the TCP
// peer, since a header could be forged.
func ClientIP(behindFly bool) func(*http.Request) string {
	return func(r *http.Request) string {
		if behindFly {
			if ip := r.Header.Get("Fly-Client-IP"); ip != "" {
				return ip
			}
		}
		host, _, err := net.SplitHostPort(r.RemoteAddr)
		if err != nil {
			return r.RemoteAddr
		}
		return host
	}
}

// NewToken is a random 256-bit token, URL-safe.
func NewToken() string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic(err) // crypto/rand never fails on supported platforms
	}
	return base64.RawURLEncoding.EncodeToString(b)
}
