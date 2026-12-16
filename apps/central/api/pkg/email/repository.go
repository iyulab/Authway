package email

import (
	"errors"
	"fmt"

	"authway/apps/central/api/pkg/tokenhash"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// Repository handles email verification and password reset database operations
type Repository struct {
	db *gorm.DB
}

// NewRepository creates a new email repository
func NewRepository(db *gorm.DB) *Repository {
	return &Repository{db: db}
}

// === Email Verification Methods ===

// CreateVerification creates a new email verification record
func (r *Repository) CreateVerification(userID uuid.UUID) (*EmailVerification, error) {
	// Generate a random token; store only its hash, keep the plaintext in
	// memory for the caller to place in the verification email link.
	token, err := tokenhash.Generate()
	if err != nil {
		return nil, fmt.Errorf("failed to generate verification token: %w", err)
	}

	verification := &EmailVerification{
		UserID:    userID,
		TokenHash: tokenhash.Hash(token),
	}

	if err := r.db.Create(verification).Error; err != nil {
		return nil, fmt.Errorf("failed to create email verification: %w", err)
	}

	verification.Token = token // in-memory only (gorm:"-"); never persisted
	return verification, nil
}

// GetVerificationByToken retrieves a verification by token
func (r *Repository) GetVerificationByToken(token string) (*EmailVerification, error) {
	var verification EmailVerification
	if err := r.db.Where("token_hash = ? AND verified = ? AND deleted_at IS NULL", tokenhash.Hash(token), false).First(&verification).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, fmt.Errorf("verification token not found")
		}
		return nil, fmt.Errorf("failed to get verification: %w", err)
	}

	return &verification, nil
}

// MarkVerificationAsVerified marks a verification as verified
func (r *Repository) MarkVerificationAsVerified(id uuid.UUID) error {
	if err := r.db.Model(&EmailVerification{}).Where("id = ?", id).Update("verified", true).Error; err != nil {
		return fmt.Errorf("failed to mark verification as verified: %w", err)
	}
	return nil
}

// DeleteVerificationsByUserID deletes all verifications for a user
func (r *Repository) DeleteVerificationsByUserID(userID uuid.UUID) error {
	if err := r.db.Where("user_id = ?", userID).Delete(&EmailVerification{}).Error; err != nil {
		return fmt.Errorf("failed to delete verifications: %w", err)
	}
	return nil
}

// === Password Reset Methods ===

// CreatePasswordReset creates a new password reset record whose link opens
// at linkHost ("" the deployment's screen).
func (r *Repository) CreatePasswordReset(userID uuid.UUID, linkHost string) (*PasswordReset, error) {
	// First, invalidate any existing unused reset tokens for this user
	if err := r.db.Model(&PasswordReset{}).
		Where("user_id = ? AND used = ?", userID, false).
		Update("used", true).Error; err != nil {
		return nil, fmt.Errorf("failed to invalidate old reset tokens: %w", err)
	}

	// Generate a random token; store only its hash, keep the plaintext in
	// memory for the caller to place in the reset email link.
	token, err := tokenhash.Generate()
	if err != nil {
		return nil, fmt.Errorf("failed to generate reset token: %w", err)
	}

	reset := &PasswordReset{
		UserID:    userID,
		TokenHash: tokenhash.Hash(token),
		LinkHost:  linkHost,
	}

	if err := r.db.Create(reset).Error; err != nil {
		return nil, fmt.Errorf("failed to create password reset: %w", err)
	}

	reset.Token = token // in-memory only (gorm:"-"); never persisted
	return reset, nil
}

// GetPasswordResetByToken retrieves a password reset by token
func (r *Repository) GetPasswordResetByToken(token string) (*PasswordReset, error) {
	var reset PasswordReset
	if err := r.db.Where("token_hash = ? AND used = ? AND deleted_at IS NULL", tokenhash.Hash(token), false).First(&reset).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, fmt.Errorf("reset token not found or already used")
		}
		return nil, fmt.Errorf("failed to get password reset: %w", err)
	}

	return &reset, nil
}

// MarkPasswordResetAsUsed marks a password reset as used
func (r *Repository) MarkPasswordResetAsUsed(id uuid.UUID) error {
	reset := &PasswordReset{}
	if err := r.db.First(reset, id).Error; err != nil {
		return fmt.Errorf("failed to find password reset: %w", err)
	}

	reset.MarkAsUsed()
	if err := r.db.Save(reset).Error; err != nil {
		return fmt.Errorf("failed to mark reset as used: %w", err)
	}

	return nil
}

// DeletePasswordResetsByUserID deletes all password resets for a user
func (r *Repository) DeletePasswordResetsByUserID(userID uuid.UUID) error {
	if err := r.db.Where("user_id = ?", userID).Delete(&PasswordReset{}).Error; err != nil {
		return fmt.Errorf("failed to delete password resets: %w", err)
	}
	return nil
}

// CleanupExpiredTokens removes the verification and reset links that can no
// longer be used — expired ones, those already set aside included — so the
// table holds only links still on their way to someone.
func (r *Repository) CleanupExpiredTokens() error {
	if err := r.db.Unscoped().Where("expires_at < NOW()").Delete(&EmailVerification{}).Error; err != nil {
		return fmt.Errorf("failed to cleanup expired verifications: %w", err)
	}
	if err := r.db.Unscoped().Where("expires_at < NOW()").Delete(&PasswordReset{}).Error; err != nil {
		return fmt.Errorf("failed to cleanup expired resets: %w", err)
	}

	return nil
}
