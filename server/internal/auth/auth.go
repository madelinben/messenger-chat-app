// Package auth hashes passwords (bcrypt) and issues/verifies session tokens (JWT, HS256).
package auth

import (
	"errors"
	"regexp"
	"strconv"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"golang.org/x/crypto/bcrypt"
)

const issuer = "messenger-chat-app"

var (
	nameRe = regexp.MustCompile(`^[A-Za-z0-9_]{3,20}$`)
	// ErrInvalid is returned for any bad token: callers should not learn why.
	ErrInvalid = errors.New("invalid token")
)

// ValidName reports whether a username is 3 to 20 letters, digits or underscores.
func ValidName(n string) bool { return nameRe.MatchString(n) }

// ValidPassword: 8 to 72 bytes (bcrypt ignores anything after 72).
func ValidPassword(p string) bool { return len(p) >= 8 && len(p) <= 72 }

type Hasher struct{ Cost int }

func (h Hasher) Hash(password string) (string, error) {
	b, err := bcrypt.GenerateFromPassword([]byte(password), h.Cost)
	return string(b), err
}

func Check(hash, password string) bool {
	return bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)) == nil
}

type Claims struct {
	UserID int64
	Name   string
}

type Tokens struct {
	secret []byte
	ttl    time.Duration
	now    func() time.Time
}

func NewTokens(secret []byte, ttl time.Duration) (*Tokens, error) {
	if len(secret) < 32 {
		return nil, errors.New("JWT secret must be at least 32 bytes")
	}
	return &Tokens{secret: secret, ttl: ttl, now: time.Now}, nil
}

func (t *Tokens) Issue(c Claims) (string, error) {
	now := t.now()
	tok := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{
		"iss":  issuer,
		"sub":  strconv.FormatInt(c.UserID, 10),
		"name": c.Name,
		"iat":  now.Unix(),
		"exp":  now.Add(t.ttl).Unix(),
	})
	return tok.SignedString(t.secret)
}

func (t *Tokens) Verify(raw string) (Claims, error) {
	tok, err := jwt.Parse(raw, func(*jwt.Token) (any, error) { return t.secret, nil },
		jwt.WithValidMethods([]string{"HS256"}), jwt.WithIssuer(issuer), jwt.WithExpirationRequired(), jwt.WithTimeFunc(t.now))
	if err != nil || !tok.Valid {
		return Claims{}, ErrInvalid
	}
	m, ok := tok.Claims.(jwt.MapClaims)
	if !ok {
		return Claims{}, ErrInvalid
	}
	sub, _ := m["sub"].(string)
	id, err := strconv.ParseInt(sub, 10, 64)
	name, _ := m["name"].(string)
	if err != nil || name == "" {
		return Claims{}, ErrInvalid
	}
	return Claims{UserID: id, Name: name}, nil
}
