package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"gitdock/internal/state"
)

const defaultHTTPTimeout = 60 * time.Second

// TestResult reports AI endpoint connectivity verification status.
type TestResult struct {
	OK        bool   `json:"ok"`
	Protocol  string `json:"protocol"`
	Model     string `json:"model"`
	LatencyMs int64  `json:"latencyMs"`
	Message   string `json:"message"`
}

func httpClient() *http.Client {
	return &http.Client{Timeout: defaultHTTPTimeout}
}

func validateConfig(cfg state.AIConfig) error {
	if strings.TrimSpace(cfg.BaseURL) == "" {
		return errors.New("请先在设置页填写 AI API Base URL")
	}
	if strings.TrimSpace(cfg.Model) == "" {
		return errors.New("请先在设置页填写 AI 模型名称 (Model)")
	}
	isLocal := strings.Contains(strings.ToLower(cfg.BaseURL), "localhost") ||
		strings.Contains(strings.ToLower(cfg.BaseURL), "127.0.0.1") ||
		cfg.Provider == "ollama"
	if !isLocal && strings.TrimSpace(cfg.APIKey) == "" {
		return errors.New("请先在设置页配置 AI API Key")
	}
	return nil
}

// Complete sends a system + user prompt to OpenAI-compatible, native Anthropic, or native Gemini APIs.
func Complete(ctx context.Context, cfg state.AIConfig, systemPrompt, userPrompt string) (string, error) {
	if err := validateConfig(cfg); err != nil {
		return "", err
	}

	proto := strings.ToLower(strings.TrimSpace(cfg.Protocol))
	if proto == "" {
		proto = "openai"
	}

	switch proto {
	case "anthropic":
		return callAnthropic(ctx, cfg, systemPrompt, userPrompt)
	case "gemini":
		return callGemini(ctx, cfg, systemPrompt, userPrompt)
	case "openai":
		return callOpenAI(ctx, cfg, systemPrompt, userPrompt)
	default:
		return "", fmt.Errorf("不支持的 AI 协议类型: %s", proto)
	}
}

// TestConnection verifies credentials, endpoint reachability, and model availability.
func TestConnection(ctx context.Context, cfg state.AIConfig) (TestResult, error) {
	res := TestResult{
		Protocol: cfg.Protocol,
		Model:    cfg.Model,
	}
	if err := validateConfig(cfg); err != nil {
		res.Message = err.Error()
		return res, nil
	}

	t0 := time.Now()
	reply, err := Complete(ctx, cfg, "You are a connectivity check helper.", "Reply with exactly: OK")
	res.LatencyMs = time.Since(t0).Milliseconds()
	if err != nil {
		res.Message = err.Error()
		return res, nil
	}
	res.OK = true
	trimmed := strings.TrimSpace(reply)
	if len(trimmed) > 60 {
		trimmed = trimmed[:60] + "..."
	}
	res.Message = fmt.Sprintf("连接成功（%dms），模型响应：%s", res.LatencyMs, trimmed)
	return res, nil
}

func callOpenAI(ctx context.Context, cfg state.AIConfig, systemPrompt, userPrompt string) (string, error) {
	base := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	endpoint := base
	if !strings.HasSuffix(endpoint, "/chat/completions") {
		endpoint = base + "/chat/completions"
	}

	payload := map[string]any{
		"model":       strings.TrimSpace(cfg.Model),
		"temperature": 0.2,
		"messages": []map[string]string{
			{"role": "system", "content": systemPrompt},
			{"role": "user", "content": userPrompt},
		},
	}

	headers := map[string]string{
		"Content-Type": "application/json",
	}
	if key := strings.TrimSpace(cfg.APIKey); key != "" {
		headers["Authorization"] = "Bearer " + key
	}

	raw, err := doJSONPost(ctx, endpoint, headers, payload)
	if err != nil {
		return "", err
	}

	var parsed struct {
		Choices []struct {
			Message struct {
				Content json.RawMessage `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return "", fmt.Errorf("解析 OpenAI 响应失败: %w", err)
	}
	if len(parsed.Choices) == 0 {
		return "", errors.New("AI 返回了空的 choices 结果")
	}

	// Content is usually a JSON string, or occasionally an array of content parts
	var asString string
	if err := json.Unmarshal(parsed.Choices[0].Message.Content, &asString); err == nil {
		return strings.TrimSpace(asString), nil
	}
	var parts []struct {
		Text string `json:"text"`
	}
	if err := json.Unmarshal(parsed.Choices[0].Message.Content, &parts); err == nil {
		var sb strings.Builder
		for _, p := range parts {
			sb.WriteString(p.Text)
		}
		if out := strings.TrimSpace(sb.String()); out != "" {
			return out, nil
		}
	}
	return "", errors.New("无法从 OpenAI 响应中提取文本内容")
}

func callAnthropic(ctx context.Context, cfg state.AIConfig, systemPrompt, userPrompt string) (string, error) {
	base := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	endpoint := base
	if !strings.HasSuffix(endpoint, "/messages") {
		if strings.HasSuffix(endpoint, "/v1") {
			endpoint = base + "/messages"
		} else {
			endpoint = base + "/v1/messages"
		}
	}

	payload := map[string]any{
		"model":       strings.TrimSpace(cfg.Model),
		"max_tokens":  4096,
		"temperature": 0.2,
		"system":      systemPrompt,
		"messages": []map[string]string{
			{"role": "user", "content": userPrompt},
		},
	}

	headers := map[string]string{
		"Content-Type":      "application/json",
		"x-api-key":         strings.TrimSpace(cfg.APIKey),
		"anthropic-version": "2023-06-01",
	}

	raw, err := doJSONPost(ctx, endpoint, headers, payload)
	if err != nil {
		return "", err
	}

	var parsed struct {
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return "", fmt.Errorf("解析 Anthropic 响应失败: %w", err)
	}
	var sb strings.Builder
	for _, blk := range parsed.Content {
		if blk.Type == "text" || blk.Type == "" {
			sb.WriteString(blk.Text)
		}
	}
	out := strings.TrimSpace(sb.String())
	if out == "" {
		return "", errors.New("Anthropic 返回了空的文本内容")
	}
	return out, nil
}

func callGemini(ctx context.Context, cfg state.AIConfig, systemPrompt, userPrompt string) (string, error) {
	base := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	model := strings.TrimPrefix(strings.TrimSpace(cfg.Model), "models/")

	endpoint := base
	if !strings.Contains(endpoint, ":generateContent") {
		if strings.HasSuffix(endpoint, "/v1beta") || strings.HasSuffix(endpoint, "/v1") {
			endpoint = fmt.Sprintf("%s/models/%s:generateContent", base, model)
		} else {
			endpoint = fmt.Sprintf("%s/v1beta/models/%s:generateContent", base, model)
		}
	}

	payload := map[string]any{
		"system_instruction": map[string]any{
			"parts": []map[string]string{{"text": systemPrompt}},
		},
		"contents": []map[string]any{
			{
				"role":  "user",
				"parts": []map[string]string{{"text": userPrompt}},
			},
		},
		"generationConfig": map[string]any{
			"temperature": 0.2,
		},
	}

	headers := map[string]string{
		"Content-Type":   "application/json",
		"x-goog-api-key": strings.TrimSpace(cfg.APIKey),
	}

	raw, err := doJSONPost(ctx, endpoint, headers, payload)
	if err != nil {
		return "", err
	}

	var parsed struct {
		Candidates []struct {
			Content struct {
				Parts []struct {
					Text string `json:"text"`
				} `json:"parts"`
			} `json:"content"`
		} `json:"candidates"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return "", fmt.Errorf("解析 Gemini 响应失败: %w", err)
	}
	if len(parsed.Candidates) == 0 {
		return "", errors.New("Gemini 返回了空的候选结果（可能触发安全过滤）")
	}

	var sb strings.Builder
	for _, p := range parsed.Candidates[0].Content.Parts {
		sb.WriteString(p.Text)
	}
	out := strings.TrimSpace(sb.String())
	if out == "" {
		return "", errors.New("Gemini 返回了空的文本内容")
	}
	return out, nil
}

func doJSONPost(ctx context.Context, endpoint string, headers map[string]string, payload any) ([]byte, error) {
	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(bodyBytes))
	if err != nil {
		return nil, fmt.Errorf("构造请求失败: %w", err)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}

	resp, err := httpClient().Do(req)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return nil, errors.New("AI 请求超时，请检查网络或更换响应更快的模型")
		}
		return nil, fmt.Errorf("连接 AI 服务失败: %w", err)
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4*1024*1024))
	if err != nil {
		return nil, fmt.Errorf("读取 AI 响应失败: %w", err)
	}

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		detail := extractErrorDetail(raw)
		switch resp.StatusCode {
		case 401, 403:
			return nil, fmt.Errorf("AI 鉴权失败 (%d)：请检查 API Key 是否有效（%s）", resp.StatusCode, detail)
		case 404:
			return nil, fmt.Errorf("AI 接口地址或模型不存在 (404)：请检查 Base URL 与 Model（%s）", detail)
		case 429:
			return nil, fmt.Errorf("AI 接口触发限流或余额不足 (429)：%s", detail)
		default:
			return nil, fmt.Errorf("AI 服务返回错误 (%d)：%s", resp.StatusCode, detail)
		}
	}
	return raw, nil
}

func extractErrorDetail(raw []byte) string {
	var envelope struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
		Message string `json:"message"`
	}
	if err := json.Unmarshal(raw, &envelope); err == nil {
		if msg := strings.TrimSpace(envelope.Error.Message); msg != "" {
			return msg
		}
		if msg := strings.TrimSpace(envelope.Message); msg != "" {
			return msg
		}
	}
	s := strings.TrimSpace(string(raw))
	if len(s) > 200 {
		s = s[:200] + "..."
	}
	return s
}

// extractJSONPayload extracts the first valid JSON object from raw model text (tolerating markdown ```json fences).
func extractJSONPayload(raw string) string {
	s := strings.TrimSpace(raw)
	if idx := strings.Index(s, "```"); idx >= 0 {
		after := s[idx+3:]
		if nl := strings.IndexByte(after, '\n'); nl >= 0 {
			after = after[nl+1:]
		}
		if end := strings.Index(after, "```"); end >= 0 {
			s = strings.TrimSpace(after[:end])
		}
	}
	start := strings.IndexByte(s, '{')
	end := strings.LastIndexByte(s, '}')
	if start >= 0 && end > start {
		return s[start : end+1]
	}
	return s
}
