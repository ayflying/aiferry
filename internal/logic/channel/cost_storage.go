package channel

import (
	"context"

	"github.com/gogf/gf/v2/database/gdb"
	"github.com/gogf/gf/v2/errors/gerror"

	"github.com/yunloli/aiferry/internal/dao"
	"github.com/yunloli/aiferry/internal/model/do"
)

func nullableFloat(value *float64) any {
	if value == nil {
		return gdb.Raw("NULL")
	}
	return *value
}

func (s *sChannel) saveCredentialCostResult(ctx context.Context, credentialID uint64, result CostResult) error {
	used, remaining := nullableFloat(result.UsedAmount), nullableFloat(result.RemainingAmount)
	snapshot := do.ChannelCredentialCostSnapshots{
		ChannelCredentialId: credentialID,
		Mode:                result.Mode,
		Currency:            result.Currency,
		QueriedAt:           result.QueriedAt,
		UsedAmount:          used,
		RemainingAmount:     remaining,
	}
	if result.PeriodStart != nil {
		snapshot.PeriodStart = *result.PeriodStart
	}
	if result.PeriodEnd != nil {
		snapshot.PeriodEnd = *result.PeriodEnd
	}
	update := do.ChannelCredentials{
		LastCostCurrency:  result.Currency,
		LastCostAt:        result.QueriedAt,
		LastCostUsed:      used,
		LastCostRemaining: remaining,
	}
	if _, err := dao.ChannelCredentialCostSnapshots.Ctx(ctx).Data(snapshot).Insert(); err != nil {
		return gerror.Wrap(err, "save channel credential cost snapshot")
	}
	if _, err := dao.ChannelCredentials.Ctx(ctx).Where(dao.ChannelCredentials.Columns().Id, credentialID).Data(update).Update(); err != nil {
		return gerror.Wrap(err, "update channel credential cost snapshot")
	}
	return nil
}

func (s *sChannel) saveChannelCostResult(ctx context.Context, channelID uint64, result CostResult) error {
	used, remaining := nullableFloat(result.UsedAmount), nullableFloat(result.RemainingAmount)
	snapshot := do.ChannelCostSnapshots{
		ChannelId:       channelID,
		Mode:            result.Mode,
		Currency:        result.Currency,
		QueriedAt:       result.QueriedAt,
		UsedAmount:      used,
		RemainingAmount: remaining,
	}
	if result.PeriodStart != nil {
		snapshot.PeriodStart = *result.PeriodStart
	}
	if result.PeriodEnd != nil {
		snapshot.PeriodEnd = *result.PeriodEnd
	}
	channelUpdate := do.Channels{
		LastCostCurrency:  result.Currency,
		LastCostAt:        result.QueriedAt,
		LastCostUsed:      used,
		LastCostRemaining: remaining,
	}
	if _, err := dao.ChannelCostSnapshots.Ctx(ctx).Data(snapshot).Insert(); err != nil {
		return gerror.Wrap(err, "save cost snapshot")
	}
	if _, err := dao.Channels.Ctx(ctx).Where(dao.Channels.Columns().Id, channelID).Data(channelUpdate).Update(); err != nil {
		return gerror.Wrap(err, "update channel cost snapshot")
	}
	return nil
}
