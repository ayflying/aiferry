package admin

import (
	"github.com/gogf/gf/v2/net/ghttp"

	adminapi 	"github.com/yunloli/aiferry/api/admin"
	"github.com/yunloli/aiferry/internal/buildinfo"
	"github.com/yunloli/aiferry/internal/logic/system"
)

func (c *Controller) registerSystemRoutes(group *ghttp.RouterGroup) {
	group.GET("/system", c.systemInfo)
	group.GET("/system/basic", c.getBaseSettings)
	group.PUT("/system/basic", c.updateBaseSettings)
	group.GET("/system/currency-rate", c.getCurrencyRate)
	group.GET("/system/information", c.getSystemInformation)
	group.PUT("/system/information", c.updateSystemInformation)
	group.GET("/system/settings", c.getSystemSettings)
	group.PUT("/system/settings", c.updateSystemSettings)
	group.GET("/system/model-quality", c.getModelQualitySettings)
	group.PUT("/system/model-quality", c.updateModelQualitySettings)
	group.GET("/system/model-quality/events", c.listModelQualityEvents)
	group.GET("/system/sensitive-words", c.getSensitiveWordSettings)
	group.PUT("/system/sensitive-words", c.updateSensitiveWordSettings)
	group.GET("/system/request-firewall", c.getRequestFirewallSettings)
	group.PUT("/system/request-firewall", c.updateRequestFirewallSettings)
	group.GET("/system/mail", c.getMailSettings)
	group.PUT("/system/mail", c.updateMailSettings)
	group.POST("/system/mail/test", c.sendMailTest)
}

func (c *Controller) systemInfo(r *ghttp.Request) {
	name := system.DefaultSystemInformation().SystemName
	if information, err := c.settings.GetSystemInformation(r.Context()); err == nil {
		name = information.SystemName
	}
	respond(r, map[string]any{
		"name":       name,
		"adminMode":  "casdoor",
		"database":   "mysql",
		"cache":      "redis",
		"apiVersion": "v1",
		"version":    buildinfo.RuntimeVersion(),
		"revision":   buildinfo.Revision,
	}, nil)
}

func (c *Controller) getBaseSettings(r *ghttp.Request) {
	data, err := c.settings.GetBase(r.Context())
	respond(r, data, err)
}

func (c *Controller) updateBaseSettings(r *ghttp.Request) {
	var input adminapi.BaseSettingsInput
	if !parse(r, &input) {
		return
	}
	data, err := c.settings.UpdateBase(r.Context(), input)
	respond(r, data, err)
}

// getCurrencyRate 返回当前生效的折算汇率：管理端用它确认自动汇率取到了没有。
func (c *Controller) getCurrencyRate(r *ghttp.Request) {
	rate := c.settings.CurrencyRate(r.Context())
	respond(r, adminapi.CurrencyRateView{
		Display:   c.settings.DisplayCurrency(r.Context()),
		Base:      rate.Base,
		Rates:     rate.Rates,
		Source:    rate.Source,
		UpdatedAt: rate.UpdatedAt,
	}, nil)
}

func (c *Controller) getSystemInformation(r *ghttp.Request) {
	data, err := c.settings.GetSystemInformation(r.Context())
	respond(r, data, err)
}

func (c *Controller) updateSystemInformation(r *ghttp.Request) {
	var input adminapi.SystemInformationInput
	if !parse(r, &input) {
		return
	}
	data, err := c.settings.UpdateSystemInformation(r.Context(), input)
	respond(r, data, err)
}

func (c *Controller) getSystemSettings(r *ghttp.Request) {
	data, err := c.settings.Get(r.Context())
	respond(r, data, err)
}

func (c *Controller) updateSystemSettings(r *ghttp.Request) {
	var input adminapi.SystemResilienceSettingsInput
	if !parse(r, &input) {
		return
	}
	data, err := c.settings.Update(r.Context(), input)
	respond(r, data, err)
}

func (c *Controller) getModelQualitySettings(r *ghttp.Request) {
	data, err := c.settings.GetModelQualitySettings(r.Context())
	respond(r, data, err)
}

func (c *Controller) updateModelQualitySettings(r *ghttp.Request) {
	var input adminapi.ModelQualitySettingsInput
	if !parse(r, &input) {
		return
	}
	data, err := c.settings.UpdateModelQualitySettings(r.Context(), input)
	respond(r, data, err)
}

func (c *Controller) listModelQualityEvents(r *ghttp.Request) {
	data, err := c.settings.ListModelQualityEvents(r.Context(), adminapi.ModelQualityEventsInput{
		Page: r.GetQuery("page", 1).Int(), PageSize: r.GetQuery("pageSize", 50).Int(),
	})
	respond(r, data, err)
}

func (c *Controller) getSensitiveWordSettings(r *ghttp.Request) {
	data, err := c.settings.GetSensitiveWordSettings(r.Context())
	respond(r, data, err)
}

func (c *Controller) updateSensitiveWordSettings(r *ghttp.Request) {
	var input adminapi.SensitiveWordSettingsInput
	if !parse(r, &input) {
		return
	}
	data, err := c.settings.UpdateSensitiveWordSettings(r.Context(), input)
	respond(r, data, err)
}

func (c *Controller) getRequestFirewallSettings(r *ghttp.Request) {
	data, err := c.settings.GetRequestFirewallSettings(r.Context())
	respond(r, data, err)
}

func (c *Controller) updateRequestFirewallSettings(r *ghttp.Request) {
	var input adminapi.RequestFirewallSettingsInput
	if !parse(r, &input) {
		return
	}
	data, err := c.settings.UpdateRequestFirewallSettings(r.Context(), input)
	if err == nil && c.firewall != nil {
		c.firewall.SetSettings(data)
	}
	respond(r, data, err)
}

func (c *Controller) getMailSettings(r *ghttp.Request) {
	data, err := c.settings.GetMailSettings(r.Context())
	respond(r, data, err)
}

func (c *Controller) updateMailSettings(r *ghttp.Request) {
	var input adminapi.MailSettingsInput
	if !parse(r, &input) {
		return
	}
	data, err := c.settings.UpdateMailSettings(r.Context(), input)
	respond(r, data, err)
}

func (c *Controller) sendMailTest(r *ghttp.Request) {
	var input adminapi.MailTestInput
	if !parse(r, &input) {
		return
	}
	respond(r, map[string]any{}, c.mail.SendTest(r.Context(), input.Recipient))
}
