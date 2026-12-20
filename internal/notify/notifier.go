package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/smtp"
	"strings"
	"sync"
	"time"

	"softweb/internal/bus"
	"softweb/internal/config"
	"softweb/internal/netutil"
)

const (
	alertDedupeWindow  = 60 * time.Second
	alertDedupeMaxKeys = 512
)

type Notifier struct {
	eb           bus.EventBus
	cfg          *config.Config
	client       *http.Client
	dedupeMu     sync.Mutex
	lastAlertAt  map[string]time.Time
}

func NewNotifier(eb bus.EventBus, cfg *config.Config) *Notifier {
	n := &Notifier{
		eb:          eb,
		cfg:         cfg,
		client:      netutil.NewSafeHTTPClient(10*time.Second, config.DynamicProxyFunc(cfg)),
		lastAlertAt: make(map[string]time.Time),
	}

	if eb != nil {
		eb.Subscribe(bus.EventDownloadFailed, n.handleDownloadFailed)
		eb.Subscribe(bus.EventMetaRefreshFailed, n.handleMetaRefreshFailed)
		eb.Subscribe(bus.EventSyncDone, n.handleSyncDone)
	}

	return n
}

func (n *Notifier) effectiveWeComURL() string {
	if n.cfg == nil {
		return ""
	}
	n.cfg.RLock()
	defer n.cfg.RUnlock()
	if u := strings.TrimSpace(n.cfg.Notify.WeComWebhook); u != "" {
		return u
	}
	if n.cfg.Notify.WeCom.Enabled {
		return strings.TrimSpace(n.cfg.Notify.WeCom.WebhookURL)
	}
	return ""
}

func (n *Notifier) effectiveDingTalkURL() string {
	if n.cfg == nil {
		return ""
	}
	n.cfg.RLock()
	defer n.cfg.RUnlock()
	if u := strings.TrimSpace(n.cfg.Notify.DingTalkWebhook); u != "" {
		return u
	}
	if n.cfg.Notify.DingTalk.Enabled {
		return strings.TrimSpace(n.cfg.Notify.DingTalk.WebhookURL)
	}
	return ""
}

func (n *Notifier) effectiveEmailConfig() config.EmailNotifyConfig {
	if n.cfg == nil {
		return config.EmailNotifyConfig{}
	}
	n.cfg.RLock()
	defer n.cfg.RUnlock()
	ec := n.cfg.Notify.Email
	if len(ec.To) > 0 {
		ec.To = append([]string{}, ec.To...)
	}
	return ec
}

func (n *Notifier) hasAnyChannel() bool {
	if n.effectiveWeComURL() != "" || n.effectiveDingTalkURL() != "" {
		return true
	}
	ec := n.effectiveEmailConfig()
	return ec.Enabled && strings.TrimSpace(ec.SMTPHost) != "" && len(ec.To) > 0
}

func (n *Notifier) shouldThrottleAlert(key string) bool {
	if key == "" {
		return false
	}
	now := time.Now()
	n.dedupeMu.Lock()
	defer n.dedupeMu.Unlock()
	if len(n.lastAlertAt) >= alertDedupeMaxKeys {
		for k, ts := range n.lastAlertAt {
			if now.Sub(ts) > alertDedupeWindow {
				delete(n.lastAlertAt, k)
			}
		}
		if len(n.lastAlertAt) >= alertDedupeMaxKeys {
			n.lastAlertAt = make(map[string]time.Time)
		}
	}
	if prev, ok := n.lastAlertAt[key]; ok && now.Sub(prev) < alertDedupeWindow {
		return true
	}
	n.lastAlertAt[key] = now
	return false
}

func (n *Notifier) handleDownloadFailed(ctx context.Context, event bus.Event) error {
	payload, ok := event.Payload.(*bus.DownloadFailedPayload)
	if !ok || payload == nil {
		return nil
	}
	if n.shouldThrottleAlert("dl_fail:" + payload.SoftwareID + ":" + payload.Stage) {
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
	if n.shouldThrottleAlert("meta_fail:" + payload.Source) {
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

	// 仅在存在实际同步任务且已配置任意通知通道时发送汇总
	if (payload.TotalTasks == 0 && payload.FailedTasks == 0) || !n.hasAnyChannel() {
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

// Broadcast 多渠道异步统一广播通知
func (n *Notifier) Broadcast(title, markdownContent, level string) {
	if wecomURL := n.effectiveWeComURL(); wecomURL != "" {
		go func(u string) {
			if err := n.sendWeCom(u, markdownContent); err != nil {
				log.Printf("[Notifier] Failed to send WeCom alert: %v", err)
			}
		}(wecomURL)
	}

	if dingURL := n.effectiveDingTalkURL(); dingURL != "" {
		go func(u string) {
			if err := n.sendDingTalk(u, title, markdownContent); err != nil {
				log.Printf("[Notifier] Failed to send DingTalk alert: %v", err)
			}
		}(dingURL)
	}

	if emailCfg := n.effectiveEmailConfig(); emailCfg.Enabled && strings.TrimSpace(emailCfg.SMTPHost) != "" && len(emailCfg.To) > 0 {
		go func(ec config.EmailNotifyConfig) {
			if err := n.sendEmail(ec, title, markdownContent); err != nil {
				log.Printf("[Notifier] Failed to send email alert: %v", err)
			}
		}(emailCfg)
	}
}

// SendTest 同步执行告警通道连通性实测，返回各通道真实结果或明确错误。
func (n *Notifier) SendTest(channel, title, markdownContent string) (string, error) {
	chLower := strings.ToLower(strings.TrimSpace(channel))
	wantAll := chLower == "" || strings.Contains(chLower, "全部") || strings.Contains(chLower, "所有") || chLower == "all"
	wantWeCom := wantAll || strings.Contains(chLower, "wecom") || strings.Contains(chLower, "企业微信")
	wantDingTalk := wantAll || strings.Contains(chLower, "dingtalk") || strings.Contains(chLower, "钉钉")
	wantEmail := wantAll || strings.Contains(chLower, "email") || strings.Contains(chLower, "smtp") || strings.Contains(chLower, "邮件")
	wantFeishu := !wantAll && (strings.Contains(chLower, "feishu") || strings.Contains(chLower, "飞书"))

	if wantFeishu {
		return "", fmt.Errorf("飞书群机器人通道暂未支持，请在系统配置中心配置企业微信或钉钉 Webhook")
	}

	var succeeded []string
	var errs []string
	attempted := 0

	if wantWeCom {
		if u := n.effectiveWeComURL(); u != "" {
			attempted++
			if err := n.sendWeCom(u, markdownContent); err != nil {
				errs = append(errs, "企业微信: "+err.Error())
			} else {
				succeeded = append(succeeded, "企业微信")
			}
		} else if !wantAll {
			return "", fmt.Errorf("企业微信 Webhook 尚未配置，请先在「系统配置中心」填写并保存")
		}
	}

	if wantDingTalk {
		if u := n.effectiveDingTalkURL(); u != "" {
			attempted++
			if err := n.sendDingTalk(u, title, markdownContent); err != nil {
				errs = append(errs, "钉钉: "+err.Error())
			} else {
				succeeded = append(succeeded, "钉钉")
			}
		} else if !wantAll {
			return "", fmt.Errorf("钉钉 Webhook 尚未配置，请先在「系统配置中心」填写并保存")
		}
	}

	if wantEmail {
		ec := n.effectiveEmailConfig()
		if ec.Enabled && strings.TrimSpace(ec.SMTPHost) != "" && len(ec.To) > 0 {
			attempted++
			if err := n.sendEmail(ec, title, markdownContent); err != nil {
				errs = append(errs, "SMTP邮件: "+err.Error())
			} else {
				succeeded = append(succeeded, "SMTP邮件")
			}
		} else if !wantAll {
			return "", fmt.Errorf("SMTP 邮件通知尚未启用或配置不完整")
		}
	}

	if attempted == 0 {
		return "", fmt.Errorf("当前未配置任何已启用的告警通道（企业微信 / 钉钉 / SMTP），请先前往「系统配置中心」配置")
	}

	if len(errs) > 0 {
		if len(succeeded) > 0 {
			return "", fmt.Errorf("部分通道发送失败（成功: %s；失败: %s）", strings.Join(succeeded, "、"), strings.Join(errs, "; "))
		}
		return "", fmt.Errorf("%s", strings.Join(errs, "; "))
	}

	return fmt.Sprintf("测试告警已成功送达：%s", strings.Join(succeeded, "、")), nil
}

func checkWebhookResponse(resp *http.Response) error {
	bodyBytes, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	var apiResp struct {
		ErrCode int    `json:"errcode"`
		ErrMsg  string `json:"errmsg"`
	}
	parsedJSON := len(bodyBytes) > 0 && json.Unmarshal(bodyBytes, &apiResp) == nil
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		if parsedJSON && apiResp.ErrMsg != "" {
			return fmt.Errorf("HTTP %d (errcode=%d): %s", resp.StatusCode, apiResp.ErrCode, apiResp.ErrMsg)
		}
		return fmt.Errorf("Webhook 网关返回异常状态 HTTP %d", resp.StatusCode)
	}
	if parsedJSON && apiResp.ErrCode != 0 {
		return fmt.Errorf("网关拒绝 (errcode=%d): %s", apiResp.ErrCode, apiResp.ErrMsg)
	}
	return nil
}

func (n *Notifier) sendWeCom(webhookURL, markdown string) error {
	if _, err := netutil.ValidateTargetURL(context.Background(), webhookURL); err != nil {
		return fmt.Errorf("Webhook 地址未通过安全校验: %w", err)
	}
	body := map[string]interface{}{
		"msgtype": "markdown",
		"markdown": map[string]string{
			"content": markdown,
		},
	}
	data, _ := json.Marshal(body)

	resp, err := n.client.Post(webhookURL, "application/json", bytes.NewReader(data))
	if err != nil {
		return fmt.Errorf("%s", netutil.SanitizeError(err))
	}
	defer resp.Body.Close()
	return checkWebhookResponse(resp)
}

func (n *Notifier) sendDingTalk(webhookURL, title, markdown string) error {
	if _, err := netutil.ValidateTargetURL(context.Background(), webhookURL); err != nil {
		return fmt.Errorf("Webhook 地址未通过安全校验: %w", err)
	}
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
		return fmt.Errorf("%s", netutil.SanitizeError(err))
	}
	defer resp.Body.Close()
	return checkWebhookResponse(resp)
}

func sanitizeSMTPHeaderValue(v string) string {
	return strings.NewReplacer("\r", "", "\n", "").Replace(strings.TrimSpace(v))
}

func (n *Notifier) sendEmail(emailCfg config.EmailNotifyConfig, subject, body string) error {
	if strings.TrimSpace(emailCfg.SMTPHost) == "" || len(emailCfg.To) == 0 {
		return fmt.Errorf("SMTP 服务器或收件人未配置")
	}

	safeFrom := sanitizeSMTPHeaderValue(emailCfg.From)
	safeSubject := sanitizeSMTPHeaderValue(subject)
	safeTo := make([]string, 0, len(emailCfg.To))
	for _, recipient := range emailCfg.To {
		if cleaned := sanitizeSMTPHeaderValue(recipient); cleaned != "" {
			safeTo = append(safeTo, cleaned)
		}
	}
	if len(safeTo) == 0 {
		return fmt.Errorf("未配置有效的邮件收件人")
	}

	addr := fmt.Sprintf("%s:%d", strings.TrimSpace(emailCfg.SMTPHost), emailCfg.SMTPPort)
	auth := smtp.PlainAuth("", emailCfg.Username, emailCfg.Password, strings.TrimSpace(emailCfg.SMTPHost))

	msg := []byte(fmt.Sprintf("From: %s\r\nTo: %s\r\nSubject: %s\r\nContent-Type: text/plain; charset=UTF-8\r\n\r\n%s",
		safeFrom, strings.Join(safeTo, ","), safeSubject, body))

	return smtp.SendMail(addr, auth, safeFrom, safeTo, msg)
}
