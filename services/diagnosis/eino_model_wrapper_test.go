package diagnosis

import (
	"context"
	"errors"
	"io"
	"testing"
	"time"

	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"
	"go.uber.org/zap"
)

// stubChatModel 最小可用的 model.BaseChatModel：Generate/Stream 都由测试直接给定。
type stubChatModel struct {
	genResp   *schema.Message
	genErr    error
	chunks    []*schema.Message
	stream    *schema.StreamReader[*schema.Message]
	streamErr error
}

func (s *stubChatModel) Generate(ctx context.Context, msgs []*schema.Message, opts ...model.Option) (*schema.Message, error) {
	return s.genResp, s.genErr
}

func (s *stubChatModel) Stream(ctx context.Context, msgs []*schema.Message, opts ...model.Option) (*schema.StreamReader[*schema.Message], error) {
	if s.streamErr != nil {
		return nil, s.streamErr
	}
	if s.stream != nil {
		return s.stream, nil
	}
	return schema.StreamReaderFromArray(s.chunks), nil
}

func msgWithUsage(content string, prompt, completion int) *schema.Message {
	return &schema.Message{
		Role:    schema.Assistant,
		Content: content,
		ResponseMeta: &schema.ResponseMeta{
			Usage: &schema.TokenUsage{
				PromptTokens:     prompt,
				CompletionTokens: completion,
				TotalTokens:      prompt + completion,
			},
		},
	}
}

// Generate/Stream 必须按上下文 source 与成败各记一次 llm_calls_total。
func TestTokenTracking_RecordsCallResult(t *testing.T) {
	baseOK := counterValue(t, "llm_calls_total", map[string]string{"origin": LLMSourceChat, "result": "success"})
	baseErr := counterValue(t, "llm_calls_total", map[string]string{"origin": LLMSourceDiagnosis, "result": "error"})

	okWrapper := NewTokenTrackingChatModel(&stubChatModel{genResp: msgWithUsage("ok", 1, 1)}, zap.NewNop())
	if _, err := okWrapper.Generate(WithLLMSource(context.Background(), LLMSourceChat), nil); err != nil {
		t.Fatalf("Generate 失败: %v", err)
	}
	if got := counterValue(t, "llm_calls_total", map[string]string{"origin": LLMSourceChat, "result": "success"}) - baseOK; got != 1 {
		t.Fatalf("成功调用应 +1，got %v", got)
	}

	errWrapper := NewTokenTrackingChatModel(&stubChatModel{genErr: errors.New("boom")}, zap.NewNop())
	if _, err := errWrapper.Generate(WithLLMSource(context.Background(), LLMSourceDiagnosis), nil); err == nil {
		t.Fatal("Generate 应返回错误")
	}
	if got := counterValue(t, "llm_calls_total", map[string]string{"origin": LLMSourceDiagnosis, "result": "error"}) - baseErr; got != 1 {
		t.Fatalf("失败调用应 +1，got %v", got)
	}
}

// 流式调用在流结束时记账；初始建流失败立即记 error。
func TestTokenTrackingStream_RecordsCallResult(t *testing.T) {
	baseOK := counterValue(t, "llm_calls_total", map[string]string{"origin": LLMSourceChat, "result": "success"})
	baseErr := counterValue(t, "llm_calls_total", map[string]string{"origin": LLMSourceChat, "result": "error"})

	okWrapper := NewTokenTrackingChatModel(&stubChatModel{chunks: []*schema.Message{msgWithUsage("ok", 1, 1)}}, zap.NewNop())
	sr, err := okWrapper.Stream(WithLLMSource(context.Background(), LLMSourceChat), nil)
	if err != nil {
		t.Fatalf("Stream 失败: %v", err)
	}
	for {
		if _, err := sr.Recv(); err != nil {
			break
		}
	}
	waitFor(t, func() bool {
		return counterValue(t, "llm_calls_total", map[string]string{"origin": LLMSourceChat, "result": "success"})-baseOK == 1
	})

	errWrapper := NewTokenTrackingChatModel(&stubChatModel{streamErr: errors.New("connect failed")}, zap.NewNop())
	if _, err := errWrapper.Stream(WithLLMSource(context.Background(), LLMSourceChat), nil); err == nil {
		t.Fatal("Stream 应返回错误")
	}
	if got := counterValue(t, "llm_calls_total", map[string]string{"origin": LLMSourceChat, "result": "error"}) - baseErr; got != 1 {
		t.Fatalf("建流失败应 +1，got %v", got)
	}
}
func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("等待指标更新超时")
}

func tokenCounters(t *testing.T) (float64, float64) {
	t.Helper()
	return counterValue(t, "llm_tokens_total", map[string]string{"token_type": "input"}),
		counterValue(t, "llm_tokens_total", map[string]string{"token_type": "output"})
}

// Generate：真实 usage 记 token，并记一次调用耗时。
func TestTokenTrackingGenerate_RecordsUsageAndDuration(t *testing.T) {
	baseIn, baseOut := tokenCounters(t)
	baseDur := histSampleCount(t, "llm_call_duration_seconds", nil)

	wrapper := NewTokenTrackingChatModel(&stubChatModel{genResp: msgWithUsage("ok", 7, 9)}, zap.NewNop())
	if _, err := wrapper.Generate(context.Background(), nil); err != nil {
		t.Fatalf("Generate 失败: %v", err)
	}

	gotIn, gotOut := tokenCounters(t)
	if gotIn-baseIn != 7 || gotOut-baseOut != 9 {
		t.Fatalf("token 应 +7/+9，got %v/%v", gotIn-baseIn, gotOut-baseOut)
	}
	if got := histSampleCount(t, "llm_call_duration_seconds", nil) - baseDur; got != 1 {
		t.Fatalf("llm_call_duration_seconds 应 +1，got %v", got)
	}
}

// Generate 失败：仍记耗时，不记任何 token（不得估算）。
func TestTokenTrackingGenerate_ErrorRecordsDurationWithoutTokens(t *testing.T) {
	baseIn, baseOut := tokenCounters(t)
	baseDur := histSampleCount(t, "llm_call_duration_seconds", nil)

	wrapper := NewTokenTrackingChatModel(&stubChatModel{genErr: errors.New("boom")}, zap.NewNop())
	if _, err := wrapper.Generate(context.Background(), nil); err == nil {
		t.Fatal("应返回错误")
	}

	gotIn, gotOut := tokenCounters(t)
	if gotIn != baseIn || gotOut != baseOut {
		t.Fatalf("失败调用不得记 token，got %v/%v", gotIn-baseIn, gotOut-baseOut)
	}
	if got := histSampleCount(t, "llm_call_duration_seconds", nil) - baseDur; got != 1 {
		t.Fatalf("失败调用也应记耗时，got %v", got)
	}
}

// Generate 无 usage：只记耗时，不记 token。
func TestTokenTrackingGenerate_NoUsageNoTokens(t *testing.T) {
	baseIn, baseOut := tokenCounters(t)
	baseDur := histSampleCount(t, "llm_call_duration_seconds", nil)

	wrapper := NewTokenTrackingChatModel(&stubChatModel{genResp: &schema.Message{Role: schema.Assistant, Content: "ok"}}, zap.NewNop())
	if _, err := wrapper.Generate(context.Background(), nil); err != nil {
		t.Fatalf("Generate 失败: %v", err)
	}

	gotIn, gotOut := tokenCounters(t)
	if gotIn != baseIn || gotOut != baseOut {
		t.Fatalf("无 usage 不得记 token，got %v/%v", gotIn-baseIn, gotOut-baseOut)
	}
	if got := histSampleCount(t, "llm_call_duration_seconds", nil) - baseDur; got != 1 {
		t.Fatalf("耗时应 +1，got %v", got)
	}
}

// Stream：透传全部 chunk，只按末 chunk 的 usage 记一次 token，流结束记全流耗时。
func TestTokenTrackingStream_AggregatesFinalUsageOnce(t *testing.T) {
	baseIn, baseOut := tokenCounters(t)
	baseDur := histSampleCount(t, "llm_call_duration_seconds", nil)

	inner := &stubChatModel{chunks: []*schema.Message{
		{Role: schema.Assistant, Content: "a"},
		msgWithUsage("b", 5, 6),
		msgWithUsage("", 7, 8),
	}}
	wrapper := NewTokenTrackingChatModel(inner, zap.NewNop())

	sr, err := wrapper.Stream(context.Background(), nil)
	if err != nil {
		t.Fatalf("Stream 失败: %v", err)
	}
	var contents []string
	for {
		chunk, err := sr.Recv()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatalf("Recv 失败: %v", err)
		}
		contents = append(contents, chunk.Content)
	}
	sr.Close()

	if len(contents) != 3 || contents[0] != "a" || contents[1] != "b" {
		t.Fatalf("chunk 必须原样透传，got %v", contents)
	}

	waitFor(t, func() bool {
		return histSampleCount(t, "llm_call_duration_seconds", nil)-baseDur == 1
	})
	gotIn, gotOut := tokenCounters(t)
	if gotIn-baseIn != 7 || gotOut-baseOut != 8 {
		t.Fatalf("只应按末 chunk usage 记一次（+7/+8），got %v/%v", gotIn-baseIn, gotOut-baseOut)
	}
}

// Stream 提前断流：消费端关闭后内层仍产出真实 usage —— 统一口径下必须记录（服务端确实返回了 usage），
// 同时仍要记已消耗的流耗时。
func TestTokenTrackingStream_EarlyCloseRecordsReceivedUsage(t *testing.T) {
	baseIn, baseOut := tokenCounters(t)
	baseDur := histSampleCount(t, "llm_call_duration_seconds", nil)

	innerSR, innerSW := schema.Pipe[*schema.Message](0)
	wrapper := NewTokenTrackingChatModel(&stubChatModel{stream: innerSR}, zap.NewNop())

	sr, err := wrapper.Stream(context.Background(), nil)
	if err != nil {
		t.Fatalf("Stream 失败: %v", err)
	}
	if closed := innerSW.Send(&schema.Message{Role: schema.Assistant, Content: "a"}, nil); closed {
		t.Fatal("内层流不应被关闭")
	}
	if _, err := sr.Recv(); err != nil {
		t.Fatalf("首个 chunk 读取失败: %v", err)
	}
	sr.Close() // 消费端提前关闭

	// 内层此时才产出带 usage 的末 chunk：包装层必须发现下游已关闭并不记 token。
	innerSW.Send(msgWithUsage("", 5, 6), nil)
	innerSW.Close()

	waitFor(t, func() bool {
		return histSampleCount(t, "llm_call_duration_seconds", nil)-baseDur == 1
	})
	gotIn, gotOut := tokenCounters(t)
	if gotIn-baseIn != 5 || gotOut-baseOut != 6 {
		t.Fatalf("已收到的真实 usage 必须记录（+5/+6），got %v/%v", gotIn-baseIn, gotOut-baseOut)
	}
}

// Stream 内层在 usage chunk 之后报错：真实 usage 仍要记录。
func TestTokenTrackingStream_InnerErrorAfterUsageRecordsTokens(t *testing.T) {
	baseIn, baseOut := tokenCounters(t)
	baseDur := histSampleCount(t, "llm_call_duration_seconds", nil)

	innerSR, innerSW := schema.Pipe[*schema.Message](0)
	wrapper := NewTokenTrackingChatModel(&stubChatModel{stream: innerSR}, zap.NewNop())

	sr, err := wrapper.Stream(context.Background(), nil)
	if err != nil {
		t.Fatalf("Stream 失败: %v", err)
	}
	go func() {
		defer innerSW.Close()
		innerSW.Send(&schema.Message{Role: schema.Assistant, Content: "a"}, nil)
		innerSW.Send(msgWithUsage("", 5, 6), nil)
		innerSW.Send(nil, errors.New("upstream reset"))
	}()

	var recvErr error
	for {
		if _, err := sr.Recv(); err != nil {
			recvErr = err
			break
		}
	}
	sr.Close()
	if recvErr == nil || errors.Is(recvErr, io.EOF) {
		t.Fatalf("内层错误必须透传给消费端，got %v", recvErr)
	}

	waitFor(t, func() bool {
		return histSampleCount(t, "llm_call_duration_seconds", nil)-baseDur == 1
	})
	gotIn, gotOut := tokenCounters(t)
	if gotIn-baseIn != 5 || gotOut-baseOut != 6 {
		t.Fatalf("已收到的真实 usage 必须记录（+5/+6），got %v/%v", gotIn-baseIn, gotOut-baseOut)
	}
}

// Stream 内层报错且全程无 usage：不得记任何 token（绝不估算）。
func TestTokenTrackingStream_InnerErrorWithoutUsageNoTokens(t *testing.T) {
	baseIn, baseOut := tokenCounters(t)
	baseDur := histSampleCount(t, "llm_call_duration_seconds", nil)

	innerSR, innerSW := schema.Pipe[*schema.Message](0)
	wrapper := NewTokenTrackingChatModel(&stubChatModel{stream: innerSR}, zap.NewNop())

	sr, err := wrapper.Stream(context.Background(), nil)
	if err != nil {
		t.Fatalf("Stream 失败: %v", err)
	}
	go func() {
		defer innerSW.Close()
		innerSW.Send(&schema.Message{Role: schema.Assistant, Content: "a"}, nil)
		innerSW.Send(nil, errors.New("upstream reset"))
	}()

	for {
		if _, err := sr.Recv(); err != nil {
			break
		}
	}
	sr.Close()

	waitFor(t, func() bool {
		return histSampleCount(t, "llm_call_duration_seconds", nil)-baseDur == 1
	})
	gotIn, gotOut := tokenCounters(t)
	if gotIn != baseIn || gotOut != baseOut {
		t.Fatalf("无 usage 不得记 token，got %v/%v", gotIn-baseIn, gotOut-baseOut)
	}
}

// Stream 建流失败：记耗时，不记 token。
func TestTokenTrackingStream_StreamErrorRecordsDuration(t *testing.T) {
	baseIn, baseOut := tokenCounters(t)
	baseDur := histSampleCount(t, "llm_call_duration_seconds", nil)

	wrapper := NewTokenTrackingChatModel(&stubChatModel{streamErr: errors.New("connect failed")}, zap.NewNop())
	if _, err := wrapper.Stream(context.Background(), nil); err == nil {
		t.Fatal("应返回错误")
	}

	gotIn, gotOut := tokenCounters(t)
	if gotIn != baseIn || gotOut != baseOut {
		t.Fatalf("建流失败不得记 token，got %v/%v", gotIn-baseIn, gotOut-baseOut)
	}
	if got := histSampleCount(t, "llm_call_duration_seconds", nil) - baseDur; got != 1 {
		t.Fatalf("建流失败也应记耗时，got %v", got)
	}
}

// Stream 全流无 usage：只记耗时，不记 token。
func TestTokenTrackingStream_NoUsageNoTokens(t *testing.T) {
	baseIn, baseOut := tokenCounters(t)
	baseDur := histSampleCount(t, "llm_call_duration_seconds", nil)

	inner := &stubChatModel{chunks: []*schema.Message{
		{Role: schema.Assistant, Content: "a"},
		{Role: schema.Assistant, Content: "b"},
	}}
	wrapper := NewTokenTrackingChatModel(inner, zap.NewNop())

	sr, err := wrapper.Stream(context.Background(), nil)
	if err != nil {
		t.Fatalf("Stream 失败: %v", err)
	}
	for {
		if _, err := sr.Recv(); err != nil {
			break
		}
	}
	sr.Close()

	waitFor(t, func() bool {
		return histSampleCount(t, "llm_call_duration_seconds", nil)-baseDur == 1
	})
	gotIn, gotOut := tokenCounters(t)
	if gotIn != baseIn || gotOut != baseOut {
		t.Fatalf("无 usage 不得记 token，got %v/%v", gotIn-baseIn, gotOut-baseOut)
	}
}
