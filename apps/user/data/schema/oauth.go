package schema

import "gorm.io/gorm"

// OAuthAccount stores OAuth user identities (e.g. GitHub accounts).
type OAuthAccount struct {
	gorm.Model

	Provider  string `gorm:"size:32;not null;default:github;index" json:"provider"`
	GitHubID  int64  `gorm:"column:github_id;not null;uniqueIndex" json:"github_id"`
	Username  string `gorm:"size:128;not null;index" json:"username"`
	Name      string `gorm:"size:255" json:"name,omitempty"`
	Email     string `gorm:"size:255;index" json:"email"`
	AvatarURL string `gorm:"column:avatar_url;size:512" json:"avatar_url"`
}

func (OAuthAccount) TableName() string {
	return "oauth_accounts"
}

// Google Oauth2 struct.
type GoogleOauth2 struct {
	ID            string `json:"id"`
	Email         string `json:"email"`
	VerifiedEmail bool   `json:"verified_email"`
	Name          string `json:"name"`
	GivenName     string `json:"given_name"`
	FamilyName    string `json:"family_name"`
}
