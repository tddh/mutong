package diagnosis

import (
	"context"
	"errors"
	"testing"

	"gitee.com/tddh/mutong/interfaces"
)

type stubEmbedder struct {
	emb []float32
	err error
}

func (s *stubEmbedder) Diagnose(context.Context, interfaces.DiagnosisPrompt) (*interfaces.LLMDiagnosisResult, error) {
	return nil, nil
}
func (s *stubEmbedder) GeneratePostmortemInsights(context.Context, interfaces.PostmortemInsightsPrompt) (*interfaces.PostmortemInsightsResult, error) {
	return nil, nil
}
func (s *stubEmbedder) GenerateEmbedding(context.Context, string) ([]float32, error) {
	return s.emb, s.err
}

// Eino provider 的 embedding 委托独立 embedder（chat 与 embedding 职责分离）
func TestEinoLLMProvider_EmbeddingDelegation(t *testing.T) {
	p := &EinoLLMProvider{}
	if _, err := p.GenerateEmbedding(context.Background(), "x"); err == nil {
		t.Fatal("未注入 embedder 时应明确报错，而非静默")
	}

	want := []float32{0.1, 0.2}
	p.WithEmbedder(&stubEmbedder{emb: want})
	got, err := p.GenerateEmbedding(context.Background(), "x")
	if err != nil || len(got) != 2 || got[0] != 0.1 {
		t.Fatalf("应委托 embedder 返回向量: %v %+v", err, got)
	}

	p.WithEmbedder(&stubEmbedder{err: errors.New("api down")})
	if _, err := p.GenerateEmbedding(context.Background(), "x"); err == nil {
		t.Fatal("embedder 错误应透传")
	}
}