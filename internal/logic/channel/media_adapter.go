package channel

import (
	"context"
	"strings"

	"github.com/gogf/gf/v2/errors/gerror"

	"github.com/yunloli/aiferry/internal/logic/channeltype"
)

// AudioAdapterFor 返回渠道类型声明的音频适配器（openai / chat）。
// 渠道类型未配置时回退为 openai（标准 /audio/* 端点）。
func (s *sChannel) AudioAdapterFor(ctx context.Context, channelTypeCode string) (string, error) {
	return s.mediaAdapterFor(ctx, channelTypeCode, "audio", channeltype.AudioAdapterOpenAI, func(cfg channeltype.Config) string {
		return cfg.Audio.Adapter
	})
}

// VideoAdapterFor 返回渠道类型声明的视频适配器（openai / minimax / volcengine_ark）。
// 渠道类型未配置时回退为 openai（标准 /videos 端点）。
func (s *sChannel) VideoAdapterFor(ctx context.Context, channelTypeCode string) (string, error) {
	return s.mediaAdapterFor(ctx, channelTypeCode, "video", channeltype.VideoAdapterOpenAI, func(cfg channeltype.Config) string {
		return cfg.Video.Adapter
	})
}

func (s *sChannel) mediaAdapterFor(ctx context.Context, channelTypeCode, kind, defaultAdapter string, pick func(channeltype.Config) string) (string, error) {
	code := strings.TrimSpace(channelTypeCode)
	if code == "" {
		return defaultAdapter, nil
	}
	_, typeConfig, err := s.types.GetByCode(ctx, code)
	if err != nil {
		return "", gerror.Wrapf(err, "resolve %s adapter for channel type %s", kind, code)
	}
	if adapter := pick(typeConfig); adapter != "" {
		return adapter, nil
	}
	return defaultAdapter, nil
}
