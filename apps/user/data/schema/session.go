package schema

import "gorm.io/gorm"

type UserSession struct {
	gorm.Model

	Session    string `gorm:"size:128;not null;uniqueIndex"`
	UserID     uint   `gorm:"index"`
	GitHubID   int64  `gorm:"column:github_id;index"`
	Encryption string `gorm:"size:32"` // HS256 / AES
	IssuedAt   int64
	ExpiredAt  int64
	RevokedAt  *int64
}

func (UserSession) TableName() string {
	return "tbl_user_session"
}
