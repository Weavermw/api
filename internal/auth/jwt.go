package auth

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
)

// JWTConfig holds JWT configuration
type JWTConfig struct {
	Secret     string
	AccessTTL  time.Duration
	RefreshTTL time.Duration
	Issuer     string
}

// ValidateJWTSecret rejects missing or undersized signing keys.
func ValidateJWTSecret(secret string) error {
	if len([]byte(strings.TrimSpace(secret))) < 32 {
		return fmt.Errorf("JWT_SECRET must be configured with at least 32 bytes")
	}
	return nil
}

// Claims represents JWT claims
type Claims struct {
	UserID    uuid.UUID `json:"sub"`
	CompanyID uuid.UUID `json:"cid"`
	SessionID uuid.UUID `json:"sid"`
	jwt.RegisteredClaims
}

// JWTManager handles JWT token generation and validation
type JWTManager struct {
	config *JWTConfig
}

// NewJWTManager creates a new JWT manager
func NewJWTManager(config *JWTConfig) *JWTManager {
	return &JWTManager{
		config: config,
	}
}

// GenerateAccessToken generates a new access token
func (jm *JWTManager) GenerateAccessToken(userID, companyID, sessionID uuid.UUID) (string, error) {
	claims := Claims{
		UserID:    userID,
		CompanyID: companyID,
		SessionID: sessionID,
		RegisteredClaims: jwt.RegisteredClaims{
			IssuedAt:  jwt.NewNumericDate(time.Now()),
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(jm.config.AccessTTL)),
			Issuer:    jm.config.Issuer,
		},
	}

	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	return token.SignedString([]byte(jm.config.Secret))
}

// GenerateRefreshToken returns an opaque 256-bit random token (hex encoded).
// Only its SHA-256 hash is stored in the database, and it is rotated on every
// refresh - a UUID is not enough entropy and is guessable in structure.
func (jm *JWTManager) GenerateRefreshToken() (string, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", errors.New("failed to generate refresh token")
	}
	return hex.EncodeToString(buf), nil
}

// AccessTTL exposes the configured access-token lifetime so responses can
// report expires_in without duplicating the value.
func (jm *JWTManager) AccessTTL() time.Duration {
	return jm.config.AccessTTL
}

// ValidateAccessToken validates an access token and returns the claims
func (jm *JWTManager) ValidateAccessToken(tokenString string) (*Claims, error) {
	token, err := jwt.ParseWithClaims(tokenString, &Claims{}, func(token *jwt.Token) (interface{}, error) {
		if _, ok := token.Method.(*jwt.SigningMethodHMAC); !ok {
			return nil, errors.New("unexpected signing method")
		}
		return []byte(jm.config.Secret), nil
	})

	if err != nil {
		return nil, err
	}

	if claims, ok := token.Claims.(*Claims); ok && token.Valid {
		return claims, nil
	}

	return nil, errors.New("invalid token")
}
