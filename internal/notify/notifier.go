package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"net/smtp"
	"strings"
	"time"

	"softweb/internal/bus"
	"softweb/internal/config"
)

type Notifier struct {
	eb     bus.EventBus
	cfg    *config.Config
	client *http.Client
}

func NewNotifier(eb bus.EventBus, cfg *config.Config) *Notifier {
	n := &Notifier{
		eb:  eb,
		cfg: cfg,
		client: &http.Client{
			Timeout: 10 * time.Second,
		},
	}

	if eb != nil {
		eb.Subscribe(bus.EventDownloadFailed, n.handleDownloadFailed)
		eb.Subscribe(bus.EventMetaRefreshFailed, n.handleMetaRefreshFailed)
		eb.Subscribe(bus.EventSyncDone, n.handleSyncDone)
	}

	return n
}

func (n *Notifier) handleDownloadFailed(ctx context.Context, event bus.Event) error {
	payload, ok := event.Payload.(*bus.DownloadFailedPayload)
	if !ok || payload == nil {
		return nil
	}

	title := fmt.Sprintf("⚠️ 软件同步下载失败: %s (%s)", payload.SoftwareName, payload.Version)
	content := fmt.Sprintf("### %s\n- **软件 ID**: `%s`\n- **目标系统**: %s (%s)\n- **失败阶段**: `%s`\n- **错误详情**: `%s`\n- **发生时间**: %s",
		title, payload.SoftwareID, payload.OS, payload.Arch, payload.Stage, payload.ErrorMsg, payload.FailedAt.Format("2006-01-02 15:04:05"))

	n.Broadcast(title, content, "warning")
	return nil
}

func (n *Notifier) handleMetaRefreshFailed(ctx context.Context, event bus.Event) error {
	payload, ok := event.Payload.(*bus.MetaRefreshFailedPayload)
	if !ok || payload == nil {
		return nil
	}

	title := fmt.Sprintf("⚠️ 元数据刷新异常告警: %s", strings.ToUpper(payload.Source))
	content := fmt.Sprintf("### %s\n- **源地址**: `%s`\n- **使用本地缓存**: `%v`\n- **异常信息**: `%s`\n- **触发时间**: %s",
		title, payload.RepoURL, payload.UsingCache, payload.ErrorMsg, payload.TriggeredAt.Format("2006-01-02 15:04:05"))

	n.Broadcast(title, content, "warning")
	return nil
}

func (n *Notifier) handleSyncDone(ctx context.Context, event bus.Event) error {
	payload, ok := event.Payload.(*bus.SyncDonePayload)
	if !ok || payload == nil {
		return nil
	}

	// 仅在有失败任务或管理员显式配置时发送汇总
	if payload.FailedTasks == 0 && !n.cfg.Notify.WeCom.Enabled && !n.cfg.Notify.DingTalk.Enabled {
		return nil
	}

	statusEmoji := "✅"
	if payload.FailedTasks > 0 {
		statusEmoji = "⚠️"
	}

	title := fmt.Sprintf("%s 软件同步周期完成 [批次: %s]", statusEmoji, payload.BatchID)
	content := fmt.Sprintf("### %s\n- **总计任务**: %d\n- **成功入库**: <font color=\"info\">%d</font>\n- **失败拦截**: <font color=\"warning\">%d</font>\n- **同步耗时**: `%v`\n- **完成时间**: %s",
		title, payload.TotalTasks, payload.SucceedTasks, payload.FailedTasks, payload.Duration.Round(time.Millisecond), payload.EndTime.Format("2006-01-02 15:04:05"))

	n.Broadcast(title, content, "info")
	return nil
}

// Broadcast 多渠道统一广播通知
func (n *Notifier) Broadcast(title, markdownContent, level string) {
	// 1. 企业微信机器人 Webhook
	wecomURL := n.cfg.Notify.WeCom.WebhookURL
	if wecomURL == "" {
		wecomURL = n.cfg.Notify.WeComWebhook
	}
	if (n.cfg.Notify.WeCom.Enabled || n.cfg.Notify.WeComWebhook != "") && wecomURL != "" {
		go n.sendWeCom(wecomURL, markdownContent)
	}

	// 2. 钉钉机器人 Webhook
	dingURL := n.cfg.Notify.DingTalk.WebhookURL
	if dingURL == "" {
		dingURL = n.cfg.Notify.DingTalkWebhook
	}
	if (n.cfg.Notify.DingTalk.Enabled || n.cfg.Notify.DingTalkWebhook != "") && dingURL != "" {
		go n.sendDingTalk(dingURL, title, markdownContent)
	}

	// 3. SMTP 邮件告警
	if n.cfg.Notify.Email.Enabled && n.cfg.Notify.Email.SMTPHost != "" {
		go n.sendEmail(title, markdownContent)
	}
}


func (n *Notifier) sendWeCom(webhookURL, markdown string) {
	body := map[string]interface{}{
		"msgtype": "markdown",
		"markdown": map[string]string{
			"content": markdown,
		},
	}
	data, _ := json.Marshal(body)

	resp, err := n.client.Post(webhookURL, "application/json", bytes.NewReader(data))
	if err != nil {
		log.Printf("[Notifier] Failed to send WeCom alert: %v", err)
		return
	}
	defer resp.Body.Close()
}

func (n *Notifier) sendDingTalk(webhookURL, title, markdown string) {
	body := map[string]interface{}{
		"msgtype": "markdown",
		"markdown": map[string]string{
			"title": title,
			"text":  markdown,
		},
	}
	data, _ := json.Marshal(body)

	resp, err := n.client.Post(webhookURL, "application/json", bytes.NewReader(data))
	if err != nil {
		log.Printf("[Notifier] Failed to send DingTalk alert: %v", err)
		return
	}
	defer resp.Body.Close()
}

func (n *Notifier) sendEmail(subject, body string) {
	emailCfg := n.cfg.Notify.Email
	if emailCfg.SMTPHost == "" || len(emailCfg.To) == 0 {
		return
	}

	addr := fmt.Sprintf("%s:%d", emailCfg.SMTPHost, emailCfg.SMTPPort)
	auth := smtp.PlainAuth("", emailCfg.Username, emailCfg.Password, emailCfg.SMTPHost)

	msg := []byte(fmt.Sprintf("To: %s\r\nSubject: %s\r\nContent-Type: text/plain; charset=UTF-8\r\n\r\n%s",
		strings.Join(emailCfg.To, ","), subject, body))

	err := smtp.SendMail(addr, auth, emailCfg.From, emailCfg.To, msg)
	if err != nil {
		log.Printf("[Notifier] Failed to send email alert: %v", err)
	}
}
