package handlers

import (
	"fmt"
	"math"
	"net/http"
	"strconv"
	"unicode"

	"advanced-systembolaget-system/internal/auth"
	"advanced-systembolaget-system/internal/db"

	"github.com/gin-gonic/gin"
	"golang.org/x/crypto/bcrypt"
)

type AuthHandler struct {
	DB        *db.DB
	JWTSecret string

	limiter auth.LoginLimiter
}

// dummyHash is compared against when a username doesn't exist, so that the
// response time doesn't tell. It must have the same cost as real hashes.
var dummyHash, _ = bcrypt.GenerateFromPassword([]byte("no such user"), bcrypt.DefaultCost)

type loginRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

type loginResponse struct {
	Token string  `json:"token"`
	User  db.User `json:"user"`
}

func (h *AuthHandler) Login(c *gin.Context) {
	var req loginRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request body"})
		return
	}

	if wait := h.limiter.Attempt(c.ClientIP(), req.Username); wait > 0 {
		c.Header("Retry-After", strconv.Itoa(int(math.Ceil(wait.Seconds()))))
		c.JSON(http.StatusTooManyRequests, gin.H{"error": fmt.Sprintf("too many failed logins, try again in %d min", int(math.Ceil(wait.Minutes())))})
		return
	}

	user, err := h.DB.GetUserByUsername(req.Username)
	if err != nil {
		bcrypt.CompareHashAndPassword(dummyHash, []byte(req.Password))
		c.JSON(http.StatusUnauthorized, gin.H{"error": "invalid credentials"})
		return
	}

	if err := bcrypt.CompareHashAndPassword([]byte(user.Password), []byte(req.Password)); err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "invalid credentials"})
		return
	}

	h.limiter.Succeeded(c.ClientIP(), req.Username)

	token, err := auth.GenerateToken(h.JWTSecret, user, nil)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to generate token"})
		return
	}

	h.DB.AuditLog(user.ID, "login", "")
	c.JSON(http.StatusOK, loginResponse{Token: token, User: *user})
}

func (h *AuthHandler) Me(c *gin.Context) {
	claims := auth.ClaimsFromContext(c)
	user, err := h.DB.GetUserByID(claims.UserID)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "user not found"})
		return
	}
	c.JSON(http.StatusOK, user)
}

type changePasswordRequest struct {
	CurrentPassword string `json:"current_password"`
	NewPassword     string `json:"new_password"`
}

func ValidatePassword(password string, minLen int) string {
	if len(password) < minLen {
		return fmt.Sprintf("Password must be at least %d characters", minLen)
	}
	hasUpper := false
	hasDigit := false
	for _, ch := range password {
		if unicode.IsUpper(ch) {
			hasUpper = true
		}
		if unicode.IsDigit(ch) {
			hasDigit = true
		}
	}
	if !hasUpper {
		return "Password must contain at least one uppercase letter"
	}
	if !hasDigit {
		return "Password must contain at least one number"
	}
	return ""
}

func (h *AuthHandler) ChangePassword(c *gin.Context) {
	claims := auth.ClaimsFromContext(c)

	var req changePasswordRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request body"})
		return
	}

	user, err := h.DB.GetUserByID(claims.UserID)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "user not found"})
		return
	}

	if err := bcrypt.CompareHashAndPassword([]byte(user.Password), []byte(req.CurrentPassword)); err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "current password is incorrect"})
		return
	}

	if msg := ValidatePassword(req.NewPassword, 10); msg != "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": msg})
		return
	}

	hashed, err := bcrypt.GenerateFromPassword([]byte(req.NewPassword), bcrypt.DefaultCost)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to hash password"})
		return
	}

	if err := h.DB.UpdateUserPassword(claims.UserID, string(hashed)); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to update password"})
		return
	}

	h.DB.AuditLog(claims.UserID, "change_password", "")

	// The change ended all of the user's sessions, so replace the current one.
	user, err = h.DB.GetUserByID(claims.UserID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "password changed, please log in again"})
		return
	}
	token, err := auth.GenerateToken(h.JWTSecret, user, claims.Impersonator)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "password changed, please log in again"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "ok", "token": token})
}

func (h *AuthHandler) Impersonate(c *gin.Context) {
	claims := auth.ClaimsFromContext(c)

	targetID, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid user id"})
		return
	}

	user, err := h.DB.GetUserByID(targetID)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "user not found"})
		return
	}

	impersonator := claims.Impersonator
	if impersonator == nil {
		impersonator = &auth.Impersonator{UserID: claims.UserID, TokenVersion: claims.TokenVersion}
	}
	token, err := auth.GenerateToken(h.JWTSecret, user, impersonator)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to generate token"})
		return
	}

	h.DB.AuditLog(claims.UserID, "impersonate", fmt.Sprintf("target=%s", user.Username))
	c.JSON(http.StatusOK, loginResponse{Token: token, User: *user})
}
