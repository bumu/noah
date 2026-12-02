package repos

import (
	"context"
	"errors"

	"noah/apps/user/data/schema"

	"gorm.io/gorm"
)

type OAuthAccountRepo struct {
	Conn *gorm.DB
}

func NewOAuthAccountRepo(conn *gorm.DB) *OAuthAccountRepo {
	return &OAuthAccountRepo{Conn: conn}
}

func (r *OAuthAccountRepo) FindByID(ctx context.Context, id uint) (*schema.OAuthAccount, error) {
	dst := &schema.OAuthAccount{}
	err := r.Conn.WithContext(ctx).First(dst, id).Error
	if err != nil {
		return nil, err
	}
	return dst, nil
}

func (r *OAuthAccountRepo) FindByGitHubID(ctx context.Context, githubID int64) (*schema.OAuthAccount, error) {
	dst := &schema.OAuthAccount{}
	err := r.Conn.WithContext(ctx).Where("github_id = ?", githubID).First(dst).Error
	if err != nil {
		return nil, err
	}
	return dst, nil
}

func (r *OAuthAccountRepo) UpsertGitHubAccount(ctx context.Context, input *schema.OAuthAccount) (*schema.OAuthAccount, error) {
	var existing schema.OAuthAccount
	err := r.Conn.WithContext(ctx).Where("github_id = ?", input.GitHubID).First(&existing).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		account := &schema.OAuthAccount{
			Provider:  "github",
			GitHubID:  input.GitHubID,
			Username:  input.Username,
			Name:      input.Name,
			Email:     input.Email,
			AvatarURL: input.AvatarURL,
		}
		if err := r.Conn.WithContext(ctx).Create(account).Error; err != nil {
			return nil, err
		}
		return account, nil
	}
	if err != nil {
		return nil, err
	}

	existing.Provider = "github"
	existing.Username = input.Username
	existing.Name = input.Name
	if input.Email != "" {
		existing.Email = input.Email
	}
	existing.AvatarURL = input.AvatarURL

	if err := r.Conn.WithContext(ctx).Save(&existing).Error; err != nil {
		return nil, err
	}
	return &existing, nil
}
