package auth

import (
	"time"

	"advanced-systembolaget-system/internal/db"

	"github.com/golang-jwt/jwt/v5"
)

type Claims struct {
	UserID       int    `json:"user_id"`
	Username     string `json:"username"`
	Role         string `json:"role"`
	TokenVersion int    `json:"ver"`
	// Impersonator is the admin behind an impersonation token, nil otherwise.
	Impersonator *Impersonator `json:"imp,omitempty"`
	jwt.RegisteredClaims
}

// Impersonator identifies the admin session an impersonation token depends on.
type Impersonator struct {
	UserID       int `json:"user_id"`
	TokenVersion int `json:"ver"`
}

func GenerateToken(secret string, user *db.User, impersonator *Impersonator) (string, error) {
	claims := Claims{
		UserID:       user.ID,
		Username:     user.Username,
		Role:         user.Role,
		TokenVersion: user.TokenVersion,
		Impersonator: impersonator,
		RegisteredClaims: jwt.RegisteredClaims{
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(24 * time.Hour)),
			IssuedAt:  jwt.NewNumericDate(time.Now()),
		},
	}
	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	return token.SignedString([]byte(secret))
}

func ParseToken(secret, tokenStr string) (*Claims, error) {
	token, err := jwt.ParseWithClaims(tokenStr, &Claims{}, func(t *jwt.Token) (interface{}, error) {
		return []byte(secret), nil
	})
	if err != nil {
		return nil, err
	}
	return token.Claims.(*Claims), nil
}
