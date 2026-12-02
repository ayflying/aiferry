package system

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/gogf/gf/v2/errors/gerror"

	"github.com/yunloli/aiferry/internal/dao"
	"github.com/yunloli/aiferry/internal/model/do"
	"github.com/yunloli/aiferry/internal/model/entity"
)

func isNoRowsError(err error) bool {
	return errors.Is(err, sql.ErrNoRows)
}

// upsertSettingJSON 按键更新或插入 system_settings 行，统一供所有系统配置域复用。
func upsertSettingJSON(ctx context.Context, key, encoded, label string) error {
	result, err := dao.SystemSettings.Ctx(ctx).
		Where(do.SystemSettings{SettingKey: key}).
		Data(do.SystemSettings{ValueJson: encoded}).
		Update()
	if err != nil {
		return gerror.Wrapf(err, "update %s", label)
	}
	if affected, _ := result.RowsAffected(); affected == 0 {
		if _, err = dao.SystemSettings.Ctx(ctx).Data(do.SystemSettings{SettingKey: key, ValueJson: encoded}).Insert(); err != nil {
			return gerror.Wrapf(err, "create %s", label)
		}
	}
	return nil
}

// loadCachedSetting 先读缓存再读 system_settings 表；缺行时交由 onMissing 决定返回默认值或自动初始化。
func loadCachedSetting[T any](
	ctx context.Context,
	s *sSystem,
	settingKey, cacheKey string,
	ttl time.Duration,
	label string,
	decode func([]byte) (T, error),
	onMissing func() (T, bool, error),
) (T, error) {
	var zero T
	if cached, err := s.app.Redis.Get(ctx, cacheKey).Bytes(); err == nil {
		if settings, decodeErr := decode(cached); decodeErr == nil {
			return settings, nil
		}
	}
	var row entity.SystemSettings
	if err := dao.SystemSettings.Ctx(ctx).Where(do.SystemSettings{SettingKey: settingKey}).Scan(&row); err != nil && !isNoRowsError(err) {
		return zero, gerror.Wrapf(err, "load %s", label)
	}
	if row.SettingKey == "" {
		settings, shouldCache, err := onMissing()
		if err != nil {
			return zero, err
		}
		if shouldCache {
			if encoded, marshalErr := json.Marshal(settings); marshalErr == nil {
				_ = s.app.Redis.Set(ctx, cacheKey, encoded, ttl).Err()
			}
		}
		return settings, nil
	}
	settings, err := decode([]byte(row.ValueJson))
	if err != nil {
		return zero, gerror.Wrapf(err, "decode %s", label)
	}
	if encoded, marshalErr := json.Marshal(settings); marshalErr == nil {
		_ = s.app.Redis.Set(ctx, cacheKey, encoded, ttl).Err()
	}
	return settings, nil
}

// saveCachedSetting 单次编码后持久化到 system_settings 并原子覆盖 Redis 缓存（无需先 Del 再 Set）。
func saveCachedSetting[T any](
	ctx context.Context,
	s *sSystem,
	settingKey, cacheKey string,
	ttl time.Duration,
	label string,
	settings T,
) (T, error) {
	var zero T
	encoded, err := json.Marshal(settings)
	if err != nil {
		return zero, gerror.Wrapf(err, "encode %s", label)
	}
	if err = upsertSettingJSON(ctx, settingKey, string(encoded), label); err != nil {
		return zero, err
	}
	_ = s.app.Redis.Set(ctx, cacheKey, encoded, ttl).Err()
	return settings, nil
}
