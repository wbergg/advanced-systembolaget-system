package auth

import (
	"database/sql"
	"errors"
	"net/http"
	"strings"

	"advanced-systembolaget-system/internal/db"

	"github.com/gin-gonic/gin"
)

const claimsKey = "claims"

func ClaimsFromContext(c *gin.Context) *Claims {
	v, ok := c.Get(claimsKey)
	if !ok {
		return nil
	}
	claims, _ := v.(*Claims)
	return claims
}

// errRevoked means the token is genuine but no longer valid: the user was
// deleted, changed password, or was impersonated by someone no longer admin.
var errRevoked = errors.New("session revoked")

// checkSession compares a token with the current state of its user, and fills
// in the role and username, which may have changed since it was issued.
func checkSession(database *db.DB, claims *Claims) error {
	user, err := currentUser(database, claims.UserID, claims.TokenVersion)
	if err != nil {
		return err
	}
	if imp := claims.Impersonator; imp != nil {
		admin, err := currentUser(database, imp.UserID, imp.TokenVersion)
		if err != nil {
			return err
		}
		if admin.Role != "admin" {
			return errRevoked
		}
	}
	claims.Username = user.Username
	claims.Role = user.Role
	return nil
}

func currentUser(database *db.DB, id, tokenVersion int) (*db.User, error) {
	user, err := database.GetUserByID(id)
	if errors.Is(err, sql.ErrNoRows) || err == nil && user.TokenVersion != tokenVersion {
		return nil, errRevoked
	}
	return user, err
}

func JWTMiddleware(secret string, database *db.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		authHeader := c.GetHeader("Authorization")
		if authHeader == "" {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "missing authorization header"})
			return
		}

		tokenStr := strings.TrimPrefix(authHeader, "Bearer ")
		if tokenStr == authHeader {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "invalid authorization format"})
			return
		}

		claims, err := ParseToken(secret, tokenStr)
		if err != nil {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "invalid token"})
			return
		}

		if err := checkSession(database, claims); errors.Is(err, errRevoked) {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": err.Error()})
			return
		} else if err != nil {
			// Not a 401, which would log the user out.
			c.AbortWithStatusJSON(http.StatusInternalServerError, gin.H{"error": "failed to check session"})
			return
		}

		c.Set(claimsKey, claims)
		c.Next()
	}
}

func AdminOnly() gin.HandlerFunc {
	return func(c *gin.Context) {
		claims := ClaimsFromContext(c)
		if claims == nil || claims.Role != "admin" {
			c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"error": "admin access required"})
			return
		}
		c.Next()
	}
}
