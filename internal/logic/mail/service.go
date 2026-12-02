package mail

import (
	"context"
	"crypto/tls"
	"fmt"
	"mime"
	"net"
	stdmail "net/mail"
	"net/smtp"
	"strconv"
	"strings"
	"time"

	"github.com/gogf/gf/v2/errors/gerror"

	"github.com/yunloli/aiferry/internal/logic/app"
	"github.com/yunloli/aiferry/internal/logic/system"
	"github.com/yunloli/aiferry/internal/logic/user"
)

const (
	lowBalanceReminderTTL = 24 * time.Hour
)

type sMail struct {
	app      *app.Service
	settings *system.Service
	users    *user.Service
}

func New(appSvc *app.Service, systemSvc *system.Service, userSvc *user.Service) *sMail {
	return &sMail{app: appSvc, settings: systemSvc, users: userSvc}
}

func (s *sMail) NotifyLowBalance(ctx context.Context, userID uint64) {
	go s.notifyLowBalance(context.WithoutCancel(ctx), userID)
}

func (s *sMail) NotifyChannelLowBalance(ctx context.Context, channelID uint64, channelName string, remaining float64, currency string) {
	go s.notifyChannelLowBalance(context.WithoutCancel(ctx), channelID, channelName, remaining, currency)
}

func (s *sMail) SendTest(ctx context.Context, recipient string) error {
	recipient = strings.TrimSpace(recipient)
	if !validRecipient(recipient) {
		return gerror.New("测试收件人邮箱格式无效")
	}
	settings, err := s.settings.MailDeliverySettings(ctx)
	if err != nil {
		return err
	}
	if err = validateTestSettings(settings); err != nil {
		return err
	}
	name := s.systemName(ctx)
	return send(settings, recipient, name+" 邮件配置测试", "这是一封 "+name+" 发送的邮件配置测试。")
}

func validateTestSettings(settings system.MailDeliverySettings) error {
	if strings.TrimSpace(settings.Host) == "" {
		return gerror.New("请先保存 SMTP 主机")
	}
	if settings.Port < 1 || settings.Port > 65535 {
		return gerror.New("请先保存有效的 SMTP 端口")
	}
	if !validRecipient(settings.From) {
		return gerror.New("请先保存有效的发件人邮箱")
	}
	if settings.Username != "" && settings.Password == "" {
		return gerror.New("SMTP 用户名已填写，请先保存密码")
	}
	return nil
}

func (s *sMail) notifyLowBalance(ctx context.Context, userID uint64) {
	profile, err := s.users.Profile(ctx, userID)
	if err != nil || strings.TrimSpace(profile.Email) == "" {
		return
	}
	settings, err := s.settings.MailDeliverySettings(ctx)
	if err != nil || !settings.Enabled || profile.Balance >= settings.Threshold {
		return
	}
	key := reminderKey(profile.Id, settings.Threshold)
	created, err := s.app.Redis.SetNX(ctx, key, "1", lowBalanceReminderTTL).Result()
	if err != nil || !created {
		return
	}
	systemName, serverURL := s.templateSystemInformation(ctx)
	subject, body := renderTemplates(settings, profile, systemName, serverURL)
	if err = send(settings, profile.Email, subject, body); err != nil {
		_ = s.app.Redis.Del(ctx, key).Err()
	}
}


func send(settings system.MailDeliverySettings, recipient, subject, body string) error {
	address := net.JoinHostPort(settings.Host, strconv.Itoa(settings.Port))
	message := []byte("From: " + settings.From + "\r\n" +
		"To: " + recipient + "\r\n" +
		"Subject: " + encodeHeader(subject) + "\r\n" +
		"MIME-Version: 1.0\r\nContent-Type: text/plain; charset=UTF-8\r\n\r\n" + body)
	if settings.Security == "tls" {
		connection, err := tls.Dial("tcp", address, &tls.Config{ServerName: settings.Host, MinVersion: tls.VersionTLS12})
		if err != nil {
			return gerror.Wrap(err, "connect SMTP over TLS")
		}
		defer connection.Close()
		client, err := smtp.NewClient(connection, settings.Host)
		if err != nil {
			return gerror.Wrap(err, "create SMTP client")
		}
		defer client.Quit()
		return deliver(client, settings, recipient, message)
	}
	client, err := smtp.Dial(address)
	if err != nil {
		return gerror.Wrap(err, "connect SMTP")
	}
	defer client.Quit()
	if settings.Security == "starttls" {
		if err = client.StartTLS(&tls.Config{ServerName: settings.Host, MinVersion: tls.VersionTLS12}); err != nil {
			return gerror.Wrap(err, "start SMTP TLS")
		}
	}
	return deliver(client, settings, recipient, message)
}

func deliver(client *smtp.Client, settings system.MailDeliverySettings, recipient string, message []byte) error {
	if settings.Username != "" {
		if err := client.Auth(smtp.PlainAuth("", settings.Username, settings.Password, settings.Host)); err != nil {
			return gerror.Wrap(err, "authenticate SMTP")
		}
	}
	if err := client.Mail(settings.From); err != nil {
		return gerror.Wrap(err, "set SMTP sender")
	}
	if err := client.Rcpt(recipient); err != nil {
		return gerror.Wrap(err, "set SMTP recipient")
	}
	writer, err := client.Data()
	if err != nil {
		return gerror.Wrap(err, "open SMTP message")
	}
	if _, err = writer.Write(message); err != nil {
		_ = writer.Close()
		return gerror.Wrap(err, "write SMTP message")
	}
	return gerror.Wrap(writer.Close(), "send SMTP message")
}

func renderTemplates(settings system.MailDeliverySettings, profile user.Profile, systemName, serverURL string) (string, string) {
	replacer := strings.NewReplacer(
		"${nickname}", profile.Nickname,
		"${balance}", fmt.Sprintf("%.6f", profile.Balance),
		"${threshold}", fmt.Sprintf("%.6f", settings.Threshold),
		"${system_name}", systemName,
		"${url}", serverURL,
		"{nickname}", profile.Nickname,
		"{balance}", fmt.Sprintf("%.6f", profile.Balance),
		"{threshold}", fmt.Sprintf("%.6f", settings.Threshold),
		"{system_name}", systemName,
		"{url}", serverURL,
	)
	return replacer.Replace(settings.SubjectTemplate), replacer.Replace(settings.BodyTemplate)
}

func (s *sMail) templateSystemInformation(ctx context.Context) (string, string) {
	information, err := s.settings.GetSystemInformation(ctx)
	if err != nil {
		return system.DefaultSystemInformation().SystemName, ""
	}
	name := strings.TrimSpace(information.SystemName)
	if name == "" {
		name = system.DefaultSystemInformation().SystemName
	}
	return name, strings.TrimSpace(information.ServerURL)
}

func (s *sMail) systemName(ctx context.Context) string {
	name, _ := s.templateSystemInformation(ctx)
	return name
}

func reminderKey(userID uint64, threshold float64) string {
	return fmt.Sprintf("aiferry:mail:low-balance:%d:%.8f", userID, threshold)
}

func validRecipient(value string) bool {
	address, err := stdmail.ParseAddress(value)
	return err == nil && address.Address == value
}

func encodeHeader(value string) string {
	return mime.QEncoding.Encode("UTF-8", value)
}

type Service = sMail
