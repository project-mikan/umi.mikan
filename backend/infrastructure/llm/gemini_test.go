package llm

import (
	"context"
	"testing"
)

func TestNewGeminiClient(t *testing.T) {
	tests := []struct {
		name              string
		project           string
		location          string
		embeddingLocation string
	}{
		{
			name:              "異常系: Projectを空にするとVertex AIの接続先が決まらないのでエラーになる",
			project:           "",
			location:          "global",
			embeddingLocation: "asia-northeast1",
		},
		{
			name:              "異常系: Locationを空にするとVertex AIの接続先が決まらないのでエラーになる",
			project:           "umi-mikan-test",
			location:          "",
			embeddingLocation: "asia-northeast1",
		},
		{
			name:              "異常系: 埋め込みのLocationを空にすると埋め込みの接続先が決まらないのでエラーになる",
			project:           "umi-mikan-test",
			location:          "global",
			embeddingLocation: "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client, err := NewGeminiClient(context.Background(), tt.project, tt.location, tt.embeddingLocation)
			if err == nil {
				t.Fatal("エラーが返ることを期待したが nil だった")
			}
			if client != nil {
				t.Error("エラー時はクライアントが nil であることを期待")
			}
		})
	}
}

func TestFlexHTTPOptions(t *testing.T) {
	tests := []struct {
		name   string
		header string
		want   string
	}{
		// Flex PayGo のみを使う指定（Provisioned Throughput を先に使わない）
		{name: "正常系: Request-Typeにsharedを指定する", header: "X-Vertex-AI-LLM-Request-Type", want: "shared"},
		{name: "正常系: Shared-Request-Typeにflexを指定する", header: "X-Vertex-AI-LLM-Shared-Request-Type", want: "flex"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := flexHTTPOptions().Headers.Get(tt.header)
			if got != tt.want {
				t.Errorf("%s = %q, want %q", tt.header, got, tt.want)
			}
		})
	}

	// Flex は空き容量がないと 429 を返すため、SDK の既定の再試行を有効にする
	if flexHTTPOptions().RetryOptions == nil {
		t.Error("RetryOptions = nil, want 既定の再試行設定")
	}
}
