package diagnosis

import (
	"context"
	"errors"
	"io"
	"sync/atomic"
	"time"

	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"
	"go.uber.org/zap"
)

type TokenUsage struct {
	PromptTokens     int `json:"prompt_tokens"`
	CompletionTokens int `json:"completion_tokens"`
	TotalTokens      int `json:"total_tokens"`
	CallCount        int `json:"call_count"`
}

// streamPipeCapacity 透传管道缓冲：保留背压，同时避免逐 chunk 阻塞过紧。
const streamPipeCapacity = 8

type TokenTrackingChatModel struct {
	inner           model.BaseChatModel
	logger          *zap.Logger
	totalPrompt     atomic.Int64
	totalCompletion atomic.Int64
	totalTokens     atomic.Int64
	callCount       atomic.Int64
}

func NewTokenTrackingChatModel(inner model.BaseChatModel, logger *zap.Logger) *TokenTrackingChatModel {
	return &TokenTrackingChatModel{inner: inner, logger: logger}
}

func (t *TokenTrackingChatModel) Generate(ctx context.Context, msgs []*schema.Message, opts ...model.Option) (*schema.Message, error) {
	start := time.Now()
	source := llmSourceFromContext(ctx)
	resp, err := t.inner.Generate(ctx, msgs, opts...)
	// 失败调用同样计入耗时与结果（口径：单次模型调用）。
	RecordLLMCall(source, err == nil)
	RecordLLMCallDuration(time.Since(start))
	if err != nil {
		return resp, err
	}
	t.callCount.Add(1)
	if resp != nil && resp.ResponseMeta != nil && resp.ResponseMeta.Usage != nil {
		t.recordUsage(resp.ResponseMeta.Usage)
	}
	return resp, nil
}

func (t *TokenTrackingChatModel) Stream(ctx context.Context, msgs []*schema.Message, opts ...model.Option) (*schema.StreamReader[*schema.Message], error) {
	start := time.Now()
	source := llmSourceFromContext(ctx)
	inner, err := t.inner.Stream(ctx, msgs, opts...)
	if err != nil {
		RecordLLMCall(source, false)
		RecordLLMCallDuration(time.Since(start))
		return nil, err
	}

	sr, sw := schema.Pipe[*schema.Message](streamPipeCapacity)
	go func() {
		defer inner.Close()
		defer sw.Close()

		var lastUsage *schema.TokenUsage
		var streamErr error
		for {
			chunk, err := inner.Recv()
			if err != nil {
				if !errors.Is(err, io.EOF) {
					streamErr = err
					sw.Send(nil, err)
				}
				break
			}
			if chunk != nil && chunk.ResponseMeta != nil && chunk.ResponseMeta.Usage != nil {
				// 只保留最后一次真实 usage（末 chunk），每次调用只记一次。
				lastUsage = chunk.ResponseMeta.Usage
			}
			if sw.Send(chunk, nil) {
				// 消费端提前关闭：停止透传，但已收到的真实 usage 仍要记录。
				break
			}
		}

		RecordLLMCall(source, streamErr == nil)
		RecordLLMCallDuration(time.Since(start))
		// 统一口径：只要服务端真实返回了 usage 就记录，无论流最终是 EOF、出错还是被消费端关闭；
		// 全程无 usage 则不记（绝不估算）。
		if lastUsage == nil {
			return
		}
		t.callCount.Add(1)
		t.recordUsage(lastUsage)
	}()
	return sr, nil
}

// recordUsage 累加真实 usage（内存累计 + Prometheus 指标），不做任何估算。
func (t *TokenTrackingChatModel) recordUsage(usage *schema.TokenUsage) {
	t.totalPrompt.Add(int64(usage.PromptTokens))
	t.totalCompletion.Add(int64(usage.CompletionTokens))
	t.totalTokens.Add(int64(usage.TotalTokens))
	RecordLLMTokens(usage.PromptTokens, usage.CompletionTokens)
	t.logger.Info(
		"LLM call completed",
		zap.Int("prompt_tokens", usage.PromptTokens),
		zap.Int("completion_tokens", usage.CompletionTokens),
		zap.Int("total_tokens", usage.TotalTokens),
		zap.Int64("cumulative_calls", t.callCount.Load()),
		zap.Int64("cumulative_total_tokens", t.totalTokens.Load()),
	)
}

func (t *TokenTrackingChatModel) TokenUsage() TokenUsage {
	return TokenUsage{
		PromptTokens:     int(t.totalPrompt.Load()),
		CompletionTokens: int(t.totalCompletion.Load()),
		TotalTokens:      int(t.totalTokens.Load()),
		CallCount:        int(t.callCount.Load()),
	}
}

var _ model.BaseChatModel = (*TokenTrackingChatModel)(nil)
