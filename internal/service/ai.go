package service

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/masapico/minihub/internal/domain"
	"github.com/masapico/minihub/internal/storage"
)

const aiMaxContextBytes = 1024 * 1024
const aiMaxContextMessages = 1000
const aiMaxAttachmentRequestBytes = 70 * 1024 * 1024
const MaxDirectAIRequestBytes = aiMaxAttachmentRequestBytes + 1024*1024

var awsIMDSv6 = net.ParseIP("fd00:ec2::254")

// isBlockedMetadataIP rejects link-local and cloud metadata addresses while
// keeping loopback and RFC1918 addresses allowed for local/intranet LLMs.
func isBlockedMetadataIP(ip net.IP) bool {
	if ip == nil {
		return true
	}
	if ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsUnspecified() {
		return true
	}
	if awsIMDSv6 != nil && ip.Equal(awsIMDSv6) {
		return true
	}
	return false
}

func newAIHTTPClient() *http.Client {
	dialer := &net.Dialer{Timeout: 30 * time.Second, KeepAlive: 30 * time.Second}
	transport := &http.Transport{
		Proxy: http.ProxyFromEnvironment,
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, err
			}
			ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
			if err != nil {
				return nil, err
			}
			var safeIPs []net.IPAddr
			for _, ipAddr := range ips {
				if !isBlockedMetadataIP(ipAddr.IP) {
					safeIPs = append(safeIPs, ipAddr)
				}
			}
			if len(safeIPs) == 0 {
				return nil, errors.New("connection to blocked metadata or link-local address refused")
			}
			var lastErr error
			for _, ipAddr := range safeIPs {
				conn, err := dialer.DialContext(ctx, network, net.JoinHostPort(ipAddr.IP.String(), port))
				if err == nil {
					return conn, nil
				}
				lastErr = err
			}
			return nil, lastErr
		},
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          32,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
	}
	return &http.Client{
		Transport:     transport,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// aiMaxDirectReplyBytes limits AI canvas replies. They are kept in the browser,
// not posted to channels, so MaxMessageBytes does not apply.
const aiMaxDirectReplyBytes = 256 * 1024

var validAIID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,60}$`)

func ValidateAIAccount(a domain.AIAccount) error {
	if !validAIID.MatchString(a.ID) {
		return fmt.Errorf("ai: invalid id %q", a.ID)
	}
	if strings.TrimSpace(a.Name) == "" || utf8.RuneCountInString(a.Name) > 100 {
		return fmt.Errorf("ai %s: name must contain 1 to 100 characters", a.ID)
	}
	if strings.TrimSpace(a.Model) == "" {
		return fmt.Errorf("ai %s: model must not be blank", a.ID)
	}
	u, err := url.Parse(a.URL)
	if err != nil || u.Hostname() == "" || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || u.Fragment != "" {
		return fmt.Errorf("ai %s: invalid HTTP/HTTPS URL", a.ID)
	}
	if a.Timeout != "" {
		if d, err := time.ParseDuration(a.Timeout); err != nil || d <= 0 {
			return fmt.Errorf("ai %s: timeout must be positive", a.ID)
		}
	}
	if a.Token != "" && a.TokenEnv != "" {
		return fmt.Errorf("ai %s: token and tokenEnv cannot both be set", a.ID)
	}
	if a.Token != "" && (strings.TrimSpace(a.Token) == "" || strings.ContainsAny(a.Token, "\r\n")) {
		return fmt.Errorf("ai %s: token must not be blank or contain line breaks", a.ID)
	}
	if a.Enabled && a.TokenEnv != "" && strings.TrimSpace(os.Getenv(a.TokenEnv)) == "" {
		return fmt.Errorf("ai %s: token environment variable is missing", a.ID)
	}
	if a.Temperature != nil && (*a.Temperature < 0 || *a.Temperature > 2.0) {
		return fmt.Errorf("ai %s: temperature must be between 0.0 and 2.0", a.ID)
	}
	if a.TopP != nil && (*a.TopP < 0 || *a.TopP > 1.0) {
		return fmt.Errorf("ai %s: top_p must be between 0.0 and 1.0", a.ID)
	}
	if a.MaxTokens != nil && *a.MaxTokens <= 0 {
		return fmt.Errorf("ai %s: max_tokens must be positive", a.ID)
	}
	return nil
}

type AIAccountSummary struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type ManagedAIAccount struct {
	ID              string   `json:"id"`
	Name            string   `json:"name"`
	Enabled         bool     `json:"enabled"`
	URL             string   `json:"url"`
	Model           string   `json:"model"`
	SystemPrompt    string   `json:"systemPrompt,omitempty"`
	Timeout         string   `json:"timeout,omitempty"`
	TokenConfigured bool     `json:"tokenConfigured"`
	TokenEnv        string   `json:"tokenEnv,omitempty"`
	Groups          []string `json:"groups,omitempty"`
	Temperature     *float64 `json:"temperature,omitempty"`
	TopP            *float64 `json:"topP,omitempty"`
	MaxTokens       *int     `json:"maxTokens,omitempty"`
}

type aiEndpoint struct {
	domain.AIAccount
	token string
}

func (a aiEndpoint) RequestTimeout() time.Duration {
	if a.Timeout == "" {
		return 120 * time.Second
	}
	d, err := time.ParseDuration(a.Timeout)
	if err != nil || d <= 0 {
		return 120 * time.Second
	}
	return d
}

type aiJob struct {
	account             aiEndpoint
	author, channel, id string
	trigger             domain.Message
	attachments         []AIAttachmentPayload
}

type aiDispatcher struct {
	ctx      context.Context
	cancel   context.CancelFunc
	mu       sync.RWMutex
	accounts []aiEndpoint
	queue    chan aiJob
	wg       sync.WaitGroup
	logger   *slog.Logger
	client   *http.Client
}

func (d *aiDispatcher) setAccounts(accounts []domain.AIAccount) {
	active := []aiEndpoint{}
	for _, a := range accounts {
		if a.Enabled {
			token := a.Token
			if a.TokenEnv != "" {
				token = os.Getenv(a.TokenEnv)
			}
			active = append(active, aiEndpoint{a, token})
		}
	}
	d.mu.Lock()
	d.accounts = active
	d.mu.Unlock()
}

func (d *aiDispatcher) getAccounts() []aiEndpoint {
	d.mu.RLock()
	defer d.mu.RUnlock()
	res := make([]aiEndpoint, len(d.accounts))
	copy(res, d.accounts)
	return res
}

func canUseAI(user *domain.User, a domain.AIAccount) bool {
	if user == nil {
		return false
	}
	if len(a.Groups) == 0 {
		return true
	}
	if user.Role == domain.RoleAdmin {
		return true
	}
	for _, g := range a.Groups {
		if member(user.Groups, g) {
			return true
		}
	}
	return false
}

func (s *Service) ReloadAIAccounts(ctx context.Context) error {
	if s.ai == nil {
		return nil
	}
	accounts, err := s.storage.ListAIAccounts(ctx)
	if err != nil {
		return err
	}
	s.ai.setAccounts(accounts)
	return nil
}

// StartAI is called once at startup, before serving requests or modifying users.
func (s *Service) StartAI(ctx context.Context, logger *slog.Logger) error {
	if s.ai != nil {
		return errors.New("AI dispatcher already started")
	}
	users, err := s.storage.ListUsers(ctx)
	if err != nil {
		return err
	}
	for _, u := range users {
		if strings.HasPrefix(u.ID, "ai_") {
			return fmt.Errorf("user %s conflicts with reserved AI identity prefix ai_", u.ID)
		}
	}
	if logger == nil {
		logger = slog.Default()
	}
	workerCtx, cancel := context.WithCancel(ctx)
	d := &aiDispatcher{
		ctx: workerCtx, cancel: cancel, queue: make(chan aiJob, 32), logger: logger,
		client: newAIHTTPClient(),
	}
	s.ai = d
	if err := s.ReloadAIAccounts(ctx); err != nil {
		return err
	}
	for i := 0; i < 4; i++ {
		d.wg.Add(1)
		go func() {
			defer d.wg.Done()
			for {
				select {
				case <-d.ctx.Done():
					return
				case job := <-d.queue:
					if d.ctx.Err() != nil {
						return
					}
					s.runAI(d, job)
				}
			}
		}()
	}
	return nil
}

// CloseAI cancels outstanding requests and waits before Storage can be closed.
func (s *Service) CloseAI() {
	if s.ai != nil {
		s.ai.cancel()
		s.ai.wg.Wait()
		s.ai.client.CloseIdleConnections()
	}
}

func (s *Service) AIAccounts(ctx context.Context, userID string) ([]AIAccountSummary, error) {
	u, err := s.user(ctx, userID)
	if err != nil {
		return nil, err
	}
	result := []AIAccountSummary{}
	if s.ai != nil {
		for _, a := range s.ai.getAccounts() {
			if a.Enabled && canUseAI(u, a.AIAccount) {
				result = append(result, AIAccountSummary{a.ID, a.Name})
			}
		}
	}
	return result, nil
}

func (s *Service) enqueueAI(author, channel string, m domain.Message, attPayloads ...AIAttachmentPayload) {
	d := s.ai
	if d == nil || m.AI != nil || d.ctx.Err() != nil {
		return
	}
	wanted := map[string]bool{}
	for _, match := range mentionPattern.FindAllStringSubmatch(m.Text, -1) {
		if match[1] == "ai" {
			wanted[match[2]] = true
		}
	}
	if len(wanted) == 0 {
		return
	}
	u, err := s.user(context.Background(), author)
	if err != nil {
		return
	}
	for _, a := range d.getAccounts() {
		if !wanted[a.ID] {
			continue
		}
		if !a.Enabled || !canUseAI(u, a.AIAccount) {
			continue
		}
		var id [16]byte
		if _, err := rand.Read(id[:]); err != nil {
			d.logger.Error("create AI request identifier", "channelId", channel)
			continue
		}
		job := aiJob{account: a, author: author, channel: channel, id: hex.EncodeToString(id[:]), trigger: m, attachments: attPayloads}
		select {
		case <-d.ctx.Done():
			return
		case d.queue <- job:
		default:
			s.aiFailure(d, job, "現在AIへの依頼が混み合っています。時間をおいて再度メンションしてください。", "queue_full")
		}
	}
}

func (j aiJob) root() int64 {
	if j.trigger.ThreadRootSeq > 0 {
		return j.trigger.ThreadRootSeq
	}
	return j.trigger.Seq
}

func (s *Service) validateAIJob(ctx context.Context, j aiJob) error {
	if err := s.canPost(ctx, j.author, j.channel); err != nil {
		return err
	}
	u, err := s.user(ctx, j.author)
	if err != nil {
		return err
	}
	if !canUseAI(u, j.account.AIAccount) {
		return ErrForbidden
	}
	for _, seq := range []int64{j.root(), j.trigger.Seq} {
		m, err := s.storage.GetMessage(ctx, j.channel, seq)
		if err != nil {
			return err
		}
		m, err = s.publicMessage(ctx, j.channel, m)
		if err != nil {
			return err
		}
		if m.WithdrawnAt != nil || (seq == j.trigger.Seq && m.ID != j.trigger.ID) {
			return ErrForbidden
		}
	}
	return nil
}

type aiContentPart struct {
	Type string `json:"type"`
	Text string `json:"text,omitempty"`
	Name string `json:"name,omitempty"`
	Data string `json:"data,omitempty"`
}

type aiContextMessage struct {
	Role    string `json:"role"`
	Content any    `json:"content"`
}
type aiRequest struct {
	Model       string             `json:"model"`
	Stream      bool               `json:"stream"`
	Messages    []aiContextMessage `json:"messages"`
	Temperature *float64           `json:"temperature,omitempty"`
	TopP        *float64           `json:"top_p,omitempty"`
	MaxTokens   *int               `json:"max_tokens,omitempty"`
	// User is the calling user's ID so the AI backend can attribute usage.
	User        string             `json:"user,omitempty"`
}

var errAIContextLimit = errors.New("AI context limit exceeded")

func (s *Service) aiPayload(ctx context.Context, j aiJob) ([]byte, error) {
	if err := s.validateAIJob(ctx, j); err != nil {
		return nil, err
	}
	users, err := s.storage.ListUsers(ctx)
	if err != nil {
		return nil, err
	}
	names := map[string]string{}
	for _, u := range users {
		names[u.ID] = u.Name
	}
	p := aiRequest{
		Model:       j.account.Model,
		Messages:    []aiContextMessage{},
		Temperature: j.account.Temperature,
		TopP:        j.account.TopP,
		MaxTokens:   j.account.MaxTokens,
		User:        j.author,
	}
	if strings.TrimSpace(j.account.SystemPrompt) != "" {
		p.Messages = append(p.Messages, aiContextMessage{Role: "system", Content: j.account.SystemPrompt})
	}
	maxBytes := aiMaxContextBytes
	if len(j.attachments) > 0 {
		maxBytes = aiMaxAttachmentRequestBytes
	}
	total := 0
	count := 0
	add := func(m domain.Message) error {
		count++
		if count > aiMaxContextMessages {
			return errAIContextLimit
		}
		m, err = s.publicMessage(ctx, j.channel, m)
		if err != nil {
			return err
		}
		if m.WithdrawnAt != nil || (m.AI != nil && m.AI.Kind == "error") {
			return nil
		}
		isTrigger := (m.Seq == j.trigger.Seq && m.ID == j.trigger.ID)
		text := m.Text
		if len(m.Attachments) > 0 {
			var tags []string
			for _, att := range m.Attachments {
				tags = append(tags, fmt.Sprintf("[添付ファイル: %s]", att.Filename))
			}
			text = text + "\n" + strings.Join(tags, "\n")
		}
		item := aiContextMessage{Role: "user", Content: text}
		if m.AI != nil && m.AI.ID == j.account.ID {
			item.Role = "assistant"
		} else {
			id, name := m.UserID, names[m.UserID]
			if m.AI != nil {
				name = m.AI.Name
			}
			if name == "" {
				name = id
			}
			prefix := ""
			if isTrigger {
				nowStr := time.Now().Format("2006-01-02 15:04:05 MST")
				prefix = fmt.Sprintf("[現在日時: %s]\n", nowStr)
			}
			userText := fmt.Sprintf("%s%s (%s):\n%s", prefix, name, id, text)
			if isTrigger && len(j.attachments) > 0 {
				parts := []aiContentPart{
					{Type: "text", Text: userText},
				}
				for _, att := range j.attachments {
					parts = append(parts, aiContentPart{
						Type: "file",
						Name: att.Name,
						Data: att.Base64,
					})
				}
				item.Content = parts
			} else {
				item.Content = userText
			}
		}
		encoded, err := json.Marshal(item)
		if err != nil {
			return err
		}
		total += len(encoded)
		if total > maxBytes {
			return errAIContextLimit
		}
		p.Messages = append(p.Messages, item)
		return nil
	}
	root, err := s.storage.GetMessage(ctx, j.channel, j.root())
	if err != nil {
		return nil, err
	}
	if err := add(root); err != nil {
		return nil, err
	}
	if j.trigger.ThreadRootSeq > 0 {
		after := int64(0)
		for {
			page, err := s.storage.GetMessages(ctx, j.channel, storage.MessageQuery{ThreadRootSeq: j.root(), AfterSeq: &after, Limit: 100})
			if err != nil {
				return nil, err
			}
			done := false
			for _, m := range page.Messages {
				if m.Seq > j.trigger.Seq {
					done = true
					break
				}
				if err := add(m); err != nil {
					return nil, err
				}
				after = m.Seq
				if m.Seq == j.trigger.Seq {
					done = true
					break
				}
			}
			if done || page.NextAfter == nil || len(page.Messages) == 0 {
				break
			}
		}
	}
	b, err := json.Marshal(p)
	if len(b) > maxBytes {
		return nil, errAIContextLimit
	}
	return b, err
}

func (s *Service) runAI(d *aiDispatcher, j aiJob) {
	ctx, cancel := context.WithTimeout(d.ctx, j.account.RequestTimeout())
	defer cancel()
	body, err := s.aiPayload(ctx, j)
	if err != nil {
		if errors.Is(err, errAIContextLimit) {
			s.aiFailure(d, j, "スレッドが送信上限（1,000件・1 MiB）を超えています。短い新規投稿から呼び出してください。", "context_limit")
		} else {
			s.aiFailure(d, j, "AIへの依頼を準備できませんでした。", "context_unavailable")
		}
		return
	}
	if err := s.validateAIJob(ctx, j); err != nil {
		s.aiFailure(d, j, "AIへの依頼を送信できませんでした。時間をおいて再度お試しください。", "request_unavailable")
		return
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, j.account.URL, bytes.NewReader(body))
	if err != nil {
		s.aiFailure(d, j, "AIへの接続に失敗しました。", "request_invalid")
		return
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("X-MiniHub-Request-ID", j.id)
	if j.account.token != "" {
		req.Header.Set("Authorization", "Bearer "+j.account.token)
	}
	// No automatic retry: a lost response may already have generated an answer.
	resp, err := d.client.Do(req)
	if err != nil {
		s.aiFailure(d, j, "AIへの接続に失敗したか、処理がタイムアウトしました。時間をおいて再度お試しください。", "request_failed")
		return
	}
	defer resp.Body.Close()
	media, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if resp.StatusCode != http.StatusOK || media != "application/json" {
		s.aiFailure(d, j, "AIから正常な応答を受信できませんでした。", "response_invalid")
		return
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, aiMaxContextBytes+1))
	if err != nil || len(b) > aiMaxContextBytes {
		s.aiFailure(d, j, "AIの回答形式または回答サイズが不正です（本文は16 KiB以内）。", "response_invalid")
		return
	}
	answer, diag, ok := parseAIReply(b)
	if !ok {
		s.aiFailure(d, j, "AIの回答形式または回答サイズが不正です（本文は16 KiB以内）。", "response_invalid")
		return
	}
	if strings.TrimSpace(answer) == "" {
		attrs := append([]any{"requestBytes", len(body)}, diag.logAttrs()...)
		if diag.incomplete() {
			s.aiFailure(d, j, aiReplyIncompleteNotice, "reply_incomplete", attrs...)
		} else {
			s.aiFailure(d, j, "AIの回答が空でした。時間をおいて再度お試しください。", "reply_empty", attrs...)
		}
		return
	}
	if len(answer) > MaxMessageBytes {
		s.aiFailure(d, j, "AIの回答形式または回答サイズが不正です（本文は16 KiB以内）。", "response_invalid")
		return
	}
	if err := s.saveAIReply(d.ctx, j, answer, "answer"); err != nil {
		d.logger.Warn("AI reply not saved", "requestId", j.id, "channelId", j.channel)
	}
}

// aiReplyIncompleteNotice is shown when the AI returned no text because it hit
// the token limit or stopped after reasoning.
const aiReplyIncompleteNotice = "AIの回答が最大トークン数に達したか、思考過程だけで終了したため、本文がありません。短い内容で再度お試しいただくか、管理者にAI設定の最大トークン数の見直しを依頼してください。"

// aiReplyDiag describes an upstream reply for logs without its text.
type aiReplyDiag struct {
	finishReason     string
	reasoningBytes   int
	promptTokens     int
	completionTokens int
}

func (d aiReplyDiag) logAttrs() []any {
	return []any{"finishReason", d.finishReason, "reasoningBytes", d.reasoningBytes, "promptTokens", d.promptTokens, "completionTokens", d.completionTokens}
}

// incomplete reports whether an empty reply was cut off by the token limit or
// spent on reasoning, rather than being an empty answer.
func (d aiReplyDiag) incomplete() bool {
	return d.finishReason == "length" || d.reasoningBytes > 0
}

// parseAIReply reads the first choice of an OpenAI-compatible chat completion.
// ok is false when the body has no choice with a content field.
func parseAIReply(b []byte) (answer string, diag aiReplyDiag, ok bool) {
	var reply struct {
		Choices []struct {
			Message struct {
				Content *string `json:"content"`
				// Reasoning servers (vLLM, llama.cpp, Ollama, etc.) return the
				// thinking separately; only its size is used.
				ReasoningContent json.RawMessage `json:"reasoning_content"`
				Reasoning        json.RawMessage `json:"reasoning"`
			} `json:"message"`
			FinishReason string `json:"finish_reason"`
		} `json:"choices"`
		Usage struct {
			PromptTokens     int `json:"prompt_tokens"`
			CompletionTokens int `json:"completion_tokens"`
		} `json:"usage"`
	}
	if json.Unmarshal(b, &reply) != nil || len(reply.Choices) == 0 || reply.Choices[0].Message.Content == nil {
		return "", diag, false
	}
	c := reply.Choices[0]
	diag = aiReplyDiag{
		finishReason:     c.FinishReason,
		reasoningBytes:   rawTextBytes(c.Message.ReasoningContent) + rawTextBytes(c.Message.Reasoning),
		promptTokens:     reply.Usage.PromptTokens,
		completionTokens: reply.Usage.CompletionTokens,
	}
	return *c.Message.Content, diag, true
}

// rawTextBytes returns the length of a JSON string, or of any other non-null value.
func rawTextBytes(r json.RawMessage) int {
	var s string
	if json.Unmarshal(r, &s) == nil {
		return len(s)
	}
	if len(r) == 0 || string(r) == "null" {
		return 0
	}
	return len(r)
}

func (s *Service) aiFailure(d *aiDispatcher, j aiJob, text, code string, attrs ...any) {
	d.logger.Warn("AI request failed", append([]any{"requestId", j.id, "aiId", j.account.ID, "channelId", j.channel, "code", code}, attrs...)...)
	if d.ctx.Err() == nil {
		if err := s.saveAIReply(d.ctx, j, text, "error"); err != nil {
			d.logger.Warn("AI failure notice not saved", "requestId", j.id, "channelId", j.channel)
		}
	}
}

func (s *Service) saveAIReply(ctx context.Context, j aiJob, text, kind string) error {
	rootLock := s.channelLock("withdraw:message:" + j.channel + ":" + strconv.FormatInt(j.root(), 10))
	rootLock.Lock()
	defer rootLock.Unlock()
	if j.trigger.Seq != j.root() {
		triggerLock := s.channelLock("withdraw:message:" + j.channel + ":" + strconv.FormatInt(j.trigger.Seq, 10))
		triggerLock.Lock()
		defer triggerLock.Unlock()
	}
	if err := s.validateAIJob(ctx, j); err != nil {
		return err
	}
	m, err := s.storage.AddMessage(ctx, j.channel, domain.Message{UserID: "ai_" + j.account.ID, Text: text, ThreadRootSeq: j.root(), MentionUserIDs: []string{}, AI: &domain.AIMessage{ID: j.account.ID, Name: j.account.Name, RequestID: j.id, TriggerMessageID: j.trigger.ID, RequestedBy: j.author, Kind: kind}})
	if err != nil {
		return err
	}
	if publisher, ok := s.publisher.(ThreadPublisher); ok {
		publisher.ThreadUpdated(ctx, j.channel, j.root(), m.Seq, m.UserID)
	}
	return nil
}

func (s *Service) ListManagedAIAccounts(ctx context.Context, actorID string) ([]ManagedAIAccount, error) {
	actor, err := s.user(ctx, actorID)
	if err != nil {
		return nil, err
	}
	if actor.Role != domain.RoleAdmin {
		return nil, ErrForbidden
	}
	list, err := s.storage.ListAIAccounts(ctx)
	if err != nil {
		return nil, err
	}
	res := make([]ManagedAIAccount, len(list))
	for i, a := range list {
		res[i] = ManagedAIAccount{
			ID:              a.ID,
			Name:            a.Name,
			Enabled:         a.Enabled,
			URL:             a.URL,
			Model:           a.Model,
			SystemPrompt:    a.SystemPrompt,
			Timeout:         a.Timeout,
			TokenConfigured: a.Token != "",
			TokenEnv:        a.TokenEnv,
			Groups:          a.Groups,
			Temperature:     a.Temperature,
			TopP:            a.TopP,
			MaxTokens:       a.MaxTokens,
		}
	}
	return res, nil
}

func (s *Service) GetManagedAIAccount(ctx context.Context, actorID, id string) (*ManagedAIAccount, error) {
	actor, err := s.user(ctx, actorID)
	if err != nil {
		return nil, err
	}
	if actor.Role != domain.RoleAdmin {
		return nil, ErrForbidden
	}
	a, err := s.storage.GetAIAccount(ctx, id)
	if err != nil {
		return nil, err
	}
	return &ManagedAIAccount{
		ID:              a.ID,
		Name:            a.Name,
		Enabled:         a.Enabled,
		URL:             a.URL,
		Model:           a.Model,
		SystemPrompt:    a.SystemPrompt,
		Timeout:         a.Timeout,
		TokenConfigured: a.Token != "",
		TokenEnv:        a.TokenEnv,
		Groups:          a.Groups,
		Temperature:     a.Temperature,
		TopP:            a.TopP,
		MaxTokens:       a.MaxTokens,
	}, nil
}

func (s *Service) CreateAIAccount(ctx context.Context, actorID string, account domain.AIAccount) (*ManagedAIAccount, error) {
	actor, err := s.user(ctx, actorID)
	if err != nil {
		return nil, err
	}
	if actor.Role != domain.RoleAdmin {
		return nil, ErrForbidden
	}
	account.ID = strings.TrimSpace(account.ID)
	account.Name = strings.TrimSpace(account.Name)
	account.Model = strings.TrimSpace(account.Model)
	account.URL = strings.TrimSpace(account.URL)
	if err := ValidateAIAccount(account); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	if _, err := s.storage.GetAIAccount(ctx, account.ID); err == nil {
		return nil, ErrConflict
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	users, err := s.storage.ListUsers(ctx)
	if err != nil {
		return nil, err
	}
	for _, u := range users {
		if u.ID == "ai_"+account.ID {
			return nil, fmt.Errorf("%w: AI id conflicts with existing user ai_%s", ErrConflict, account.ID)
		}
	}
	account.Version = domain.Version
	account.Groups = unique(account.Groups)
	if err := s.storage.SaveAIAccount(ctx, &account); err != nil {
		return nil, err
	}
	if err := s.ReloadAIAccounts(ctx); err != nil {
		return nil, err
	}
	return &ManagedAIAccount{
		ID:              account.ID,
		Name:            account.Name,
		Enabled:         account.Enabled,
		URL:             account.URL,
		Model:           account.Model,
		SystemPrompt:    account.SystemPrompt,
		Timeout:         account.Timeout,
		TokenConfigured: account.Token != "",
		TokenEnv:        account.TokenEnv,
		Groups:          account.Groups,
		Temperature:     account.Temperature,
		TopP:            account.TopP,
		MaxTokens:       account.MaxTokens,
	}, nil
}

func (s *Service) UpdateAIAccount(ctx context.Context, actorID string, id string, account domain.AIAccount, keepExistingToken bool) (*ManagedAIAccount, error) {
	actor, err := s.user(ctx, actorID)
	if err != nil {
		return nil, err
	}
	if actor.Role != domain.RoleAdmin {
		return nil, ErrForbidden
	}
	existing, err := s.storage.GetAIAccount(ctx, id)
	if err != nil {
		return nil, err
	}
	account.ID = id
	account.Name = strings.TrimSpace(account.Name)
	account.Model = strings.TrimSpace(account.Model)
	account.URL = strings.TrimSpace(account.URL)
	if keepExistingToken && account.Token == "" && account.TokenEnv == "" {
		account.Token = existing.Token
		account.TokenEnv = existing.TokenEnv
	}
	if err := ValidateAIAccount(account); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	account.Version = domain.Version
	account.Groups = unique(account.Groups)
	if err := s.storage.SaveAIAccount(ctx, &account); err != nil {
		return nil, err
	}
	if err := s.ReloadAIAccounts(ctx); err != nil {
		return nil, err
	}
	return &ManagedAIAccount{
		ID:              account.ID,
		Name:            account.Name,
		Enabled:         account.Enabled,
		URL:             account.URL,
		Model:           account.Model,
		SystemPrompt:    account.SystemPrompt,
		Timeout:         account.Timeout,
		TokenConfigured: account.Token != "",
		TokenEnv:        account.TokenEnv,
		Groups:          account.Groups,
		Temperature:     account.Temperature,
		TopP:            account.TopP,
		MaxTokens:       account.MaxTokens,
	}, nil
}

func (s *Service) DeleteAIAccount(ctx context.Context, actorID, id string) error {
	actor, err := s.user(ctx, actorID)
	if err != nil {
		return err
	}
	if actor.Role != domain.RoleAdmin {
		return ErrForbidden
	}
	if err := s.storage.DeleteAIAccount(ctx, id); err != nil {
		return err
	}
	return s.ReloadAIAccounts(ctx)
}

func (s *Service) GetAIQuota(ctx context.Context, userID string) (*domain.AIQuotaResponse, error) {
	if _, err := s.user(ctx, userID); err != nil {
		return nil, err
	}
	today := time.Now().Format("2006-01-02")
	used, err := s.storage.GetAIDailyUsage(ctx, userID, today)
	if err != nil {
		return nil, err
	}
	return &domain.AIQuotaResponse{
		DailyQuota: s.aiDailyQuota,
		DailyUsed:  used,
		Enabled:    s.aiCanvasEnabled,
	}, nil
}

func (s *Service) GetAIDailyUsageSummary(ctx context.Context, actorID, date string) (*domain.AIDailyUsageSummary, error) {
	actor, err := s.user(ctx, actorID)
	if err != nil {
		return nil, err
	}
	if actor.Role != domain.RoleAdmin {
		return nil, ErrForbidden
	}
	if strings.TrimSpace(date) == "" {
		date = time.Now().Format("2006-01-02")
	}
	usageMap, err := s.storage.ListAIDailyUsage(ctx, date)
	if err != nil {
		return nil, err
	}
	users, err := s.storage.ListUsers(ctx)
	if err != nil {
		return nil, err
	}
	nameMap := make(map[string]string)
	for _, u := range users {
		nameMap[u.ID] = u.Name
	}
	entries := make([]domain.AIDailyUsageEntry, 0, len(usageMap))
	total := 0
	for uid, count := range usageMap {
		total += count
		name := nameMap[uid]
		if name == "" {
			name = uid
		}
		entries = append(entries, domain.AIDailyUsageEntry{
			UserID:   uid,
			UserName: name,
			Count:    count,
		})
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].Count == entries[j].Count {
			return entries[i].UserID < entries[j].UserID
		}
		return entries[i].Count > entries[j].Count
	})
	return &domain.AIDailyUsageSummary{
		Date:       date,
		TotalCount: total,
		UserUsage:  entries,
	}, nil
}

// DirectAITimeout returns how long DirectAICall may wait for the given account.
func (s *Service) DirectAITimeout(accountID string) time.Duration {
	if s.ai != nil {
		for _, a := range s.ai.getAccounts() {
			if a.ID == accountID && a.Enabled {
				return a.RequestTimeout()
			}
		}
	}
	return aiEndpoint{}.RequestTimeout()
}

func (s *Service) DirectAICall(ctx context.Context, userID string, req domain.AIDirectRequest) (*domain.AIDirectResponse, error) {
	if !s.aiCanvasEnabled {
		return nil, ErrForbidden
	}
	u, err := s.user(ctx, userID)
	if err != nil {
		return nil, err
	}
	if s.ai == nil {
		return nil, ErrAIUnavailable
	}
	d := s.ai
	var target *aiEndpoint
	for _, a := range d.getAccounts() {
		if a.ID == req.AIAccountID && a.Enabled {
			copyAccount := a
			target = &copyAccount
			break
		}
	}
	if target == nil {
		return nil, ErrNotFound
	}
	if !canUseAI(u, target.AIAccount) {
		return nil, ErrForbidden
	}
	if len(req.Messages) == 0 {
		return nil, fmt.Errorf("%w: messages must not be empty", ErrInvalid)
	}

	if len(req.Attachments) > MaxAttachmentCount {
		return nil, fmt.Errorf("%w: 添付ファイルは1回の送信につき%d件までです", ErrInvalid, MaxAttachmentCount)
	}
	validatedAttachments := make([]AIAttachmentPayload, 0, len(req.Attachments))
	var totalAttBytes int64
	for _, att := range req.Attachments {
		ext := strings.ToLower(filepath.Ext(att.Name))
		if !allowedAttachmentExtensions[ext] {
			return nil, fmt.Errorf("%w: 対応していないファイル形式です（Excel, Word, PowerPoint, PDF, テキスト/データ形式のみ添付可能）", ErrInvalid)
		}
		cleanName := sanitizeFilename(att.Name)
		raw, err := base64.StdEncoding.DecodeString(att.Data)
		if err != nil {
			return nil, fmt.Errorf("%w: 添付ファイルのデータ形式が正しくありません", ErrInvalid)
		}
		if len(raw) == 0 {
			return nil, fmt.Errorf("%w: ファイルが空です", ErrInvalid)
		}
		if len(raw) > MaxAttachmentFileBytes {
			return nil, fmt.Errorf("%w: ファイルサイズが上限（20 MiB）を超えています", ErrInvalid)
		}
		totalAttBytes += int64(len(raw))
		if totalAttBytes > MaxAttachmentTotalBytes {
			return nil, fmt.Errorf("%w: 添付ファイルの合計サイズが上限（50 MiB）を超えています", ErrInvalid)
		}
		validatedAttachments = append(validatedAttachments, AIAttachmentPayload{
			Name:   cleanName,
			Base64: att.Data,
		})
	}

	today := time.Now().Format("2006-01-02")
	quotaKey := userID + "\x00" + today
	s.aiQuotaMu.Lock()
	used, err := s.storage.GetAIDailyUsage(ctx, userID, today)
	if err != nil {
		s.aiQuotaMu.Unlock()
		return nil, err
	}
	if s.aiDailyQuota > 0 && used+s.aiQuotaPending[quotaKey] >= s.aiDailyQuota {
		s.aiQuotaMu.Unlock()
		return nil, ErrQuotaExceeded
	}
	s.aiQuotaPending[quotaKey]++
	s.aiQuotaMu.Unlock()
	defer func() {
		s.aiQuotaMu.Lock()
		if s.aiQuotaPending[quotaKey] <= 1 {
			delete(s.aiQuotaPending, quotaKey)
		} else {
			s.aiQuotaPending[quotaKey]--
		}
		s.aiQuotaMu.Unlock()
	}()

	// Sliding window: up to the last 10 messages
	msgs := req.Messages
	if len(msgs) > 10 {
		msgs = msgs[len(msgs)-10:]
	}

	p := aiRequest{
		Model:       target.Model,
		Messages:    []aiContextMessage{},
		Temperature: target.Temperature,
		TopP:        target.TopP,
		MaxTokens:   target.MaxTokens,
		User:        userID,
	}
	if strings.TrimSpace(target.SystemPrompt) != "" {
		p.Messages = append(p.Messages, aiContextMessage{Role: "system", Content: target.SystemPrompt})
	}

	maxBytes := aiMaxContextBytes
	if len(validatedAttachments) > 0 {
		maxBytes = aiMaxAttachmentRequestBytes
	}

	for i, m := range msgs {
		role := m.Role
		if role != "assistant" {
			role = "user"
		}
		isLast := (i == len(msgs)-1)
		if isLast && len(validatedAttachments) > 0 {
			parts := []aiContentPart{
				{Type: "text", Text: m.Content},
			}
			for _, att := range validatedAttachments {
				parts = append(parts, aiContentPart{
					Type: "file",
					Name: att.Name,
					Data: att.Base64,
				})
			}
			p.Messages = append(p.Messages, aiContextMessage{Role: role, Content: parts})
		} else {
			p.Messages = append(p.Messages, aiContextMessage{Role: role, Content: m.Content})
		}
	}

	body, err := json.Marshal(p)
	if err != nil {
		return nil, err
	}
	if len(body) > maxBytes {
		return nil, fmt.Errorf("%w: 会話履歴または添付ファイルが大きすぎます。新しい会話で、短い内容から再度お試しください", ErrInvalid)
	}

	reqCtx, cancel := context.WithTimeout(ctx, target.RequestTimeout())
	defer cancel()

	httpReq, err := http.NewRequestWithContext(reqCtx, http.MethodPost, target.URL, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "application/json")
	if target.token != "" {
		httpReq.Header.Set("Authorization", "Bearer "+target.token)
	}

	resp, err := d.client.Do(httpReq)
	if err != nil {
		// Report the transport error without the account URL.
		cause := err
		var urlErr *url.Error
		if errors.As(err, &urlErr) {
			cause = urlErr.Err
		}
		if errors.Is(reqCtx.Err(), context.DeadlineExceeded) && ctx.Err() == nil {
			d.logger.Warn("AI direct request timed out", "aiId", target.ID, "userId", userID, "timeout", target.RequestTimeout().String())
			return nil, fmt.Errorf("%w: %v", ErrAITimeout, cause)
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		d.logger.Warn("AI direct request failed", "aiId", target.ID, "userId", userID, "error", cause)
		return nil, fmt.Errorf("%w: request failed: %v", ErrAIUpstream, cause)
	}
	defer resp.Body.Close()

	contentType := resp.Header.Get("Content-Type")
	media, _, _ := mime.ParseMediaType(contentType)
	if resp.StatusCode != http.StatusOK || media != "application/json" {
		d.logger.Warn("AI direct response rejected", "aiId", target.ID, "userId", userID, "status", resp.StatusCode, "contentType", contentType)
		return nil, fmt.Errorf("%w: response status %d, content type %q", ErrAIUpstream, resp.StatusCode, contentType)
	}

	b, err := io.ReadAll(io.LimitReader(resp.Body, aiMaxContextBytes+1))
	if err != nil {
		if errors.Is(reqCtx.Err(), context.DeadlineExceeded) && ctx.Err() == nil {
			d.logger.Warn("AI direct request timed out", "aiId", target.ID, "userId", userID, "timeout", target.RequestTimeout().String())
			return nil, fmt.Errorf("%w: %v", ErrAITimeout, err)
		}
		return nil, fmt.Errorf("%w: read response: %v", ErrAIUpstream, err)
	}
	if len(b) > aiMaxContextBytes {
		d.logger.Warn("AI direct response too large", "aiId", target.ID, "userId", userID, "limitBytes", aiMaxContextBytes)
		return nil, fmt.Errorf("%w: response body exceeds %d bytes", ErrAIReplyTooLarge, aiMaxContextBytes)
	}

	answer, diag, ok := parseAIReply(b)
	if !ok {
		d.logger.Warn("AI direct response format invalid", "aiId", target.ID, "userId", userID)
		return nil, fmt.Errorf("%w: invalid response format", ErrAIUpstream)
	}
	if strings.TrimSpace(answer) == "" {
		d.logger.Warn("AI direct reply empty", append([]any{"aiId", target.ID, "userId", userID, "requestBytes", len(body)}, diag.logAttrs()...)...)
		if diag.incomplete() {
			return nil, fmt.Errorf("%w: empty reply, finish reason %q", ErrAIReplyIncomplete, diag.finishReason)
		}
		return nil, fmt.Errorf("%w: empty reply", ErrAIUpstream)
	}
	if len(answer) > aiMaxDirectReplyBytes {
		d.logger.Warn("AI direct reply too large", "aiId", target.ID, "userId", userID, "bytes", len(answer), "limitBytes", aiMaxDirectReplyBytes)
		return nil, fmt.Errorf("%w: reply exceeds %d bytes", ErrAIReplyTooLarge, aiMaxDirectReplyBytes)
	}

	newUsed, err := s.storage.IncrementAIDailyUsage(ctx, userID, today)
	if err != nil {
		newUsed = used + 1
	}

	return &domain.AIDirectResponse{
		Reply:      answer,
		DailyQuota: s.aiDailyQuota,
		DailyUsed:  newUsed,
	}, nil
}

