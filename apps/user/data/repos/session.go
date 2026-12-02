package repos

import (
	"context"

	"noah/apps/user/data/schema"

	"gorm.io/gorm"
)

type UserSessionRepo struct {
	Conn *gorm.DB
}

func NewUserSessionRepo(conn *gorm.DB) *UserSessionRepo {
	return &UserSessionRepo{Conn: conn}
}

func (r *UserSessionRepo) Create(ctx context.Context, entity *schema.UserSession) error {
	return r.Conn.WithContext(ctx).Create(entity).Error
}

func (r *UserSessionRepo) FindBySession(ctx context.Context, sessionID string) (*schema.UserSession, error) {
	dst := &schema.UserSession{}
	err := r.Conn.WithContext(ctx).Where("session = ?", sessionID).First(dst).Error
	if err != nil {
		return nil, err
	}
	return dst, nil
}

func (r *UserSessionRepo) First(ctx context.Context, token string) (*schema.UserSession, error) {
	return r.FindBySession(ctx, token)
}

func (r *UserSessionRepo) Revoke(ctx context.Context, sessionID string, revokedAt int64) error {
	return r.Conn.WithContext(ctx).
		Model(&schema.UserSession{}).
		Where("session = ? AND revoked_at IS NULL", sessionID).
		Update("revoked_at", revokedAt).Error
}

func (r *UserSessionRepo) List(ctx context.Context, limit, offset int) ([]*schema.UserSession, error) {
	dst := []*schema.UserSession{}
	err := r.Conn.WithContext(ctx).Limit(limit).Offset(offset).Find(&dst).Error
	return dst, err
}
