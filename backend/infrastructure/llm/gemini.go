package llm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"google.golang.org/genai"
)

// ErrContentBlocked はAPIのコンテンツポリシーによる永続的な生成ブロックを示すセンチネルエラー
var ErrContentBlocked = errors.New("content blocked by API policy")

const (
	// ModelGenerateContent テキスト生成に使用するモデル（temperature などのサンプリング設定は無視され固定値になる）
	ModelGenerateContent = "gemini-3.5-flash-lite"
	// ModelEmbedding embedding生成に使用するモデル
	ModelEmbedding = "gemini-embedding-001"
)

// noSafetySettings は全カテゴリの安全フィルターを無効にする設定
// 日記アプリでは個人の記録を正確に処理するためブロックなしとする
var noSafetySettings = []*genai.SafetySetting{
	{Category: genai.HarmCategoryHateSpeech, Threshold: genai.HarmBlockThresholdBlockNone},
	{Category: genai.HarmCategoryDangerousContent, Threshold: genai.HarmBlockThresholdBlockNone},
	{Category: genai.HarmCategorySexuallyExplicit, Threshold: genai.HarmBlockThresholdBlockNone},
	{Category: genai.HarmCategoryHarassment, Threshold: genai.HarmBlockThresholdBlockNone},
}

// flexHTTPOptions はテキスト生成を Flex PayGo（標準の半額・応答は遅い）で呼ぶためのヘッダーを返す
func flexHTTPOptions() *genai.HTTPOptions {
	headers := http.Header{}
	headers.Set("X-Vertex-AI-LLM-Request-Type", "shared")
	headers.Set("X-Vertex-AI-LLM-Shared-Request-Type", "flex")
	// Flex は空き容量がないと 429 を返すため、SDK の既定（5回・指数バックオフ）で再試行する
	return &genai.HTTPOptions{Headers: headers, RetryOptions: &genai.HTTPRetryOptions{}}
}

// buildBlockedContentError はコンテンツが生成されなかった場合の診断情報付きエラーを生成する
func buildBlockedContentError(resp *genai.GenerateContentResponse) error {
	if resp.PromptFeedback != nil && resp.PromptFeedback.BlockReason != "" {
		var safetyInfo strings.Builder
		for _, r := range resp.PromptFeedback.SafetyRatings {
			if r.Blocked {
				fmt.Fprintf(&safetyInfo, " [blocked category=%s probability=%s]", r.Category, r.Probability)
			}
		}
		return fmt.Errorf("%w: prompt blocked (reason=%s message=%s%s)",
			ErrContentBlocked, resp.PromptFeedback.BlockReason, resp.PromptFeedback.BlockReasonMessage, safetyInfo.String())
	}
	if len(resp.Candidates) > 0 && resp.Candidates[0].FinishReason != "" {
		return fmt.Errorf("no content generated: finish_reason=%s", resp.Candidates[0].FinishReason)
	}
	return fmt.Errorf("no content generated: empty candidates")
}

// DiaryChunkData はLLMが生成したチャンクの内容と概要を保持する
type DiaryChunkData struct {
	// Content チャンクの元テキスト（ベクトル化対象）
	Content string `json:"content"`
	// Summary チャンクの概要（1文の短い説明、検索結果表示用）
	Summary string `json:"summary"`
}

type GeminiClient struct {
	client *genai.Client
	// embeddingClient は埋め込み専用。ロケーションが文章生成と異なるため別のクライアントにする
	embeddingClient *genai.Client
}

// NewGeminiClient はVertex AI経由のクライアントを生成する（認証はADC）
func NewGeminiClient(ctx context.Context, project, location, embeddingLocation string) (*GeminiClient, error) {
	if project == "" || location == "" || embeddingLocation == "" {
		return nil, fmt.Errorf("vertex AI project and locations are required (project=%q location=%q embeddingLocation=%q)", project, location, embeddingLocation)
	}
	client, err := newVertexAIClient(ctx, project, location)
	if err != nil {
		return nil, err
	}
	embeddingClient, err := newVertexAIClient(ctx, project, embeddingLocation)
	if err != nil {
		return nil, err
	}

	return &GeminiClient{
		client:          client,
		embeddingClient: embeddingClient,
	}, nil
}

func newVertexAIClient(ctx context.Context, project, location string) (*genai.Client, error) {
	client, err := genai.NewClient(ctx, &genai.ClientConfig{
		Backend:  genai.BackendVertexAI,
		Project:  project,
		Location: location,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to create Gemini client (location=%s): %w", location, err)
	}
	return client, nil
}

func (g *GeminiClient) Close() error {
	return nil
}

func (g *GeminiClient) GenerateSummary(ctx context.Context, diaryContent string) (string, error) {
	prompt := fmt.Sprintf(`以下の日記の内容を読んで、月間サマリーを生成してください。
サマリーは以下の要件を満たしてください：
- Markdownは非対応
- 冒頭に箇条書きで特筆すべき日付と内容を最大3つ挙げる(箇条書きは「n日：」で始める。月は不要)
- 箇条書きは必ず日付の小さい順（昇順）に並べること
- 次にその月全体の傾向を300文字以内で簡潔にまとめる

形式は以下の通りにしてください：
n日：箇条書き1
n日：箇条書き2
n日：箇条書き3

<300文字以内の月全体の傾向>


日記の内容:
%s

`, diaryContent)

	contents := genai.Text(prompt)

	config := &genai.GenerateContentConfig{
		SafetySettings: noSafetySettings,
		HTTPOptions:    flexHTTPOptions(),
	}

	resp, err := g.client.Models.GenerateContent(ctx, ModelGenerateContent, contents, config)
	if err != nil {
		return "", fmt.Errorf("failed to generate content: %w", err)
	}

	if len(resp.Candidates) == 0 || resp.Candidates[0].Content == nil || len(resp.Candidates[0].Content.Parts) == 0 {
		return "", buildBlockedContentError(resp)
	}

	// The response parts contain the generated text
	if textPart := resp.Candidates[0].Content.Parts[0]; textPart != nil {
		return textPart.Text, nil
	}

	return "", fmt.Errorf("unexpected content type")
}

// LatestTrendAnalysis はトレンド分析のJSON構造体
type LatestTrendAnalysis struct {
	Health       string `json:"health"`        // 体調: "bad", "slight", "normal", "good"
	HealthReason string `json:"health_reason"` // 体調の理由（10文字以内）
	Mood         string `json:"mood"`          // 気分: "bad", "slight", "normal", "good"
	MoodReason   string `json:"mood_reason"`   // 気分の理由（10文字以内）
	Activities   string `json:"activities"`    // 活動・行動（最も重要な2-3つを箇条書きで、改行区切り）
}

func (g *GeminiClient) GenerateLatestTrend(ctx context.Context, diaryContent string, yesterday string) (string, error) {
	prompt := fmt.Sprintf(`以下は複数日分の日記です。**前日（最も新しい日）を最も重視**し、それ以前の日記は参考程度に使用して、傾向を分析してください。

【重要な分析方針】
- **昨日の日付は%sです**
- **前日（昨日）と前々日（一昨日）を比較**してください
- 体調と気分は、一昨日と比べてどうだったかという視点で評価してください
- 理由フィールドには、**一昨日との比較**と**具体的な理由**の両方を含めてください
- 理由のフォーマット: 「比較|具体的理由」（例: 前日より穏やか|仕事成果あり）

【出力形式】
以下のJSON形式で出力してください：

{
  "health": "<昨日の体調を4段階で評価: bad / slight / normal / good>",
  "health_reason": "<比較|具体的理由 の形式で20文字以内（例: 前日より改善|よく休めた）>",
  "mood": "<昨日の気分を4段階で評価: bad / slight / normal / good>",
  "mood_reason": "<比較|具体的理由 の形式で20文字以内（例: 前日より穏やか|仕事成果あり）>",
  "activities": "<活動・行動を箇条書き・階層構造で記述>"
}

【評価基準】
health（昨日の体調）:
- bad: 体調が悪い、不調、病気、疲労が激しい
- slight: やや体調が悪い、少し疲れている
- normal: 普通、特に問題なし
- good: 体調が良い、元気、健康
- **一昨日と比較して評価してください**

health_reason（体調の理由）:
- **必ず20文字以内**で記述してください
- **フォーマット**: 「比較|具体的理由」
- **比較**: 一昨日との比較を簡潔に表現（例: 前日より改善、前日より悪化、前日と同様）
- **具体的理由**: なぜそうなったかの理由（例: よく休めた、疲労蓄積、運動した）
- 例: 「前日より改善|よく休めた」「前日より悪化|睡眠不足」「前日と同様|通常通り」

mood（昨日の気分）:
- bad: 気分が悪い、落ち込んでいる、ストレスが多い
- slight: やや気分が悪い、少し憂鬱
- normal: 普通、特に問題なし
- good: 気分が良い、前向き、充実している
- **一昨日と比較して評価してください**

mood_reason（気分の理由）:
- **必ず20文字以内**で記述してください
- **フォーマット**: 「比較|具体的理由」
- **比較**: 一昨日との比較を簡潔に表現（例: 前日より穏やか、前日より低下、前日と同様）
- **具体的理由**: なぜそうなったかの理由（例: 仕事成果あり、ストレス増、楽しい出来事）
- 例: 「前日より穏やか|仕事成果あり」「前日より低下|締切接近」「前日と同様|通常通り」

activities（活動・行動）:
- **最も重要な活動を2-3つだけ選んで**記述してください
- すべての活動を列挙するのではなく、特に印象的だった活動や重要な活動のみを厳選してください
- 各活動は改行コード（\n）で区切り、行頭に「- 」を付けてください
- JSONの文字列として、改行コードは「\n」（バックスラッシュ+n）を使用してください
- 出力例: "- 朝のランニング\n- プロジェクトミーティング\n- 友人との食事"
- **重要**: 2-3項目に収まるように、簡潔に重要な活動だけを記述してください
- **重要**: 階層構造は使用せず、フラットな箇条書きのみとしてください
- Markdownは使用しないでください

【要件】
- 必ずJSON形式で出力してください
- Markdownは使用しないでください
- 具体的な日付や曜日は含めず、傾向のみを記述
- **前日（昨日）を最も重視**し、最近の様子に注目してください
- **前日（昨日）と前々日（一昨日）を比較**して評価してください
- 客観的かつ優しい語り口で
- 各フィールドは空文字列にせず、必ず内容を記述してください
- health と mood は必ず "bad", "slight", "normal", "good" のいずれか1つを選んでください
- health_reason と mood_reason は**必ず20文字以内**で記述してください
- **health_reason と mood_reason は「比較|具体的理由」の形式で記述してください**
- **比較部分**: 一昨日との比較を含めてください（例: 前日より改善、前日と同様）
- **具体的理由部分**: なぜそうなったかの理由を含めてください（例: よく休めた、仕事成果あり）
- **activities フィールドは最も重要な2-3つの活動のみを選んで記述してください**
- **activities は改行コード「\n」で区切り、階層構造を使わずフラットな箇条書きとしてください**

【日記の内容】
%s

`, yesterday, diaryContent)

	contents := genai.Text(prompt)

	// JSON出力を強制するためのスキーマを設定
	schema := &genai.Schema{
		Type: genai.TypeObject,
		Properties: map[string]*genai.Schema{
			"health": {
				Type:        genai.TypeString,
				Description: "体調を4段階で評価: bad, slight, normal, good",
			},
			"health_reason": {
				Type:        genai.TypeString,
				Description: "体調の理由を10文字以内で簡潔に",
			},
			"mood": {
				Type:        genai.TypeString,
				Description: "気分を4段階で評価: bad, slight, normal, good",
			},
			"mood_reason": {
				Type:        genai.TypeString,
				Description: "気分の理由を10文字以内で簡潔に",
			},
			"activities": {
				Type:        genai.TypeString,
				Description: "最も重要な2-3つの活動を箇条書きで記述（改行区切り、階層構造なし）",
			},
		},
		Required: []string{"health", "health_reason", "mood", "mood_reason", "activities"},
	}

	config := &genai.GenerateContentConfig{
		ResponseMIMEType: "application/json",
		ResponseSchema:   schema,
		SafetySettings:   noSafetySettings,
		HTTPOptions:      flexHTTPOptions(),
	}

	resp, err := g.client.Models.GenerateContent(ctx, ModelGenerateContent, contents, config)
	if err != nil {
		return "", fmt.Errorf("failed to generate content: %w", err)
	}

	if len(resp.Candidates) == 0 || resp.Candidates[0].Content == nil || len(resp.Candidates[0].Content.Parts) == 0 {
		return "", buildBlockedContentError(resp)
	}

	// The response parts contain the generated text
	if textPart := resp.Candidates[0].Content.Parts[0]; textPart != nil {
		return textPart.Text, nil
	}

	return "", fmt.Errorf("unexpected content type")
}

// GenerateEmbedding はテキストのベクトル埋め込みを生成する
// isDocument=true の場合はドキュメント用、false の場合はクエリ用のタスクタイプを使用
func (g *GeminiClient) GenerateEmbedding(ctx context.Context, text string, isDocument bool) ([]float32, error) {
	// TaskTypeは文字列: "RETRIEVAL_DOCUMENT" または "RETRIEVAL_QUERY"
	taskType := "RETRIEVAL_QUERY"
	if isDocument {
		taskType = "RETRIEVAL_DOCUMENT"
	}

	// gemini-embedding-001 のネイティブ次元（MRL削減なし）で最高精度を得る
	outputDim := int32(3072)
	config := &genai.EmbedContentConfig{
		TaskType:             taskType,
		OutputDimensionality: &outputDim,
	}

	// genai.Text() は []*Content を返す
	result, err := g.embeddingClient.Models.EmbedContent(ctx, ModelEmbedding, genai.Text(text), config)
	if err != nil {
		return nil, fmt.Errorf("failed to generate embedding: %w", err)
	}

	if len(result.Embeddings) == 0 {
		return nil, fmt.Errorf("no embeddings returned")
	}

	return result.Embeddings[0].Values, nil
}

// SplitDiaryIntoChunks は日記の内容を話題ごとのチャンクに分割し、各チャンクの概要も生成する
// 各チャンクは意味的に自己完結したテキストで、ベクトル検索の精度向上に使用する
// LLMの呼び出しに失敗した場合はエラーを返す（呼び出し元でフォールバック処理を行う）
func (g *GeminiClient) SplitDiaryIntoChunks(ctx context.Context, content string) ([]DiaryChunkData, error) {
	prompt := fmt.Sprintf(`以下の日記を、話題・場面ごとのチャンクに分割してください。
チャンク数はできるだけ少なくすることが重要です。

【分割ルール（必ず守ること）】
1. 同じ話題・場面・出来事に関する文章は、段落をまたいでも必ず1つのチャンクにまとめる
2. 例：「朝の出来事」が複数の段落にわたって書かれていれば、すべて1チャンクにする
3. 明らかに異なる話題・場面に切り替わった場合のみ、新しいチャンクを作る
4. チャンク数の目安: 300文字に対して1つ程度
5. 細かく分割しすぎない: 「朝食を食べた」「仕事をした」「夜に映画を見た」は3チャンクではなく、関連性があれば1〜2チャンクにまとめる
6. contentは元の日記の文章をそのまま使う（要約・改変・省略禁止）
7. チャンク間で内容が重複しないようにする
8. summaryはそのチャンクの内容を1文で簡潔にまとめた日本語（句点「。」で終わる）

日記:
%s`, content)

	contents := genai.Text(prompt)

	// JSON出力を強制するためのスキーマを設定
	schema := &genai.Schema{
		Type: genai.TypeArray,
		Items: &genai.Schema{
			Type: genai.TypeObject,
			Properties: map[string]*genai.Schema{
				"content": {
					Type:        genai.TypeString,
					Description: "元の日記テキストをそのまま使ったチャンク本文",
				},
				"summary": {
					Type:        genai.TypeString,
					Description: "チャンクの内容を1文で簡潔にまとめた日本語（句点「。」で終わる）",
				},
			},
			Required: []string{"content", "summary"},
		},
	}

	config := &genai.GenerateContentConfig{
		ResponseMIMEType: "application/json",
		ResponseSchema:   schema,
		SafetySettings:   noSafetySettings,
		HTTPOptions:      flexHTTPOptions(),
	}

	resp, err := g.client.Models.GenerateContent(ctx, ModelGenerateContent, contents, config)
	if err != nil {
		return nil, fmt.Errorf("failed to split diary into chunks: %w", err)
	}

	if len(resp.Candidates) == 0 || resp.Candidates[0].Content == nil || len(resp.Candidates[0].Content.Parts) == 0 {
		return nil, buildBlockedContentError(resp)
	}

	textPart := resp.Candidates[0].Content.Parts[0]
	if textPart == nil {
		return nil, fmt.Errorf("nil content part returned from chunk splitting")
	}

	var chunks []DiaryChunkData
	if err := json.Unmarshal([]byte(textPart.Text), &chunks); err != nil {
		return nil, fmt.Errorf("failed to parse chunk splitting response as JSON: %w", err)
	}

	// 空のチャンクを除去
	result := make([]DiaryChunkData, 0, len(chunks))
	for _, c := range chunks {
		if trimmed := strings.TrimSpace(c.Content); trimmed != "" {
			result = append(result, DiaryChunkData{
				Content: trimmed,
				Summary: strings.TrimSpace(c.Summary),
			})
		}
	}
	if len(result) == 0 {
		return nil, fmt.Errorf("no valid chunks returned from chunk splitting")
	}

	return result, nil
}

func (g *GeminiClient) GenerateHighlights(ctx context.Context, diaryContent string) (string, error) {
	prompt := fmt.Sprintf(`以下の日記の内容を読んで、特に重要だと思う部分を1~3箇所抽出してください。

【抽出基準】
- 感情が強く表れている部分
- 印象的な出来事やエピソード
- 日記の中で特に伝えたい内容
- 重要な決断や気づき

【重要な注意事項】
- **start** は元の日記テキストにおける文字開始位置（0から始まる）
- **end** は元の日記テキストにおける文字終了位置
- **text** は抽出した実際のテキスト（元の日記から完全に一致する文字列）
- start と end は必ず元の日記テキストの正確な位置を指定してください
- 改行や空白も含めて、元のテキストと完全に一致するように抽出してください
- 1つのハイライトは最低10文字、最大200文字程度
- 文の途中で切らず、意味のある単位で抽出

以下のJSON形式で出力してください：
[
  {
    "start": 0,
    "end": 25,
    "text": "実際に抽出したテキスト"
  },
  {
    "start": 50,
    "end": 100,
    "text": "実際に抽出したテキスト"
  }
]

日記の内容:
%s

`, diaryContent)

	contents := genai.Text(prompt)

	// JSON出力を強制するためのスキーマを設定
	schema := &genai.Schema{
		Type: genai.TypeArray,
		Items: &genai.Schema{
			Type: genai.TypeObject,
			Properties: map[string]*genai.Schema{
				"start": {
					Type:        genai.TypeInteger,
					Description: "ハイライト開始位置（0から始まる文字位置）",
				},
				"end": {
					Type:        genai.TypeInteger,
					Description: "ハイライト終了位置（文字位置）",
				},
				"text": {
					Type:        genai.TypeString,
					Description: "抽出した実際のテキスト",
				},
			},
			Required: []string{"start", "end", "text"},
		},
	}

	config := &genai.GenerateContentConfig{
		ResponseMIMEType: "application/json",
		ResponseSchema:   schema,
		SafetySettings:   noSafetySettings,
		HTTPOptions:      flexHTTPOptions(),
	}

	resp, err := g.client.Models.GenerateContent(ctx, ModelGenerateContent, contents, config)
	if err != nil {
		return "", fmt.Errorf("failed to generate content: %w", err)
	}

	if len(resp.Candidates) == 0 || resp.Candidates[0].Content == nil || len(resp.Candidates[0].Content.Parts) == 0 {
		return "", buildBlockedContentError(resp)
	}

	// The response parts contain the generated text
	if textPart := resp.Candidates[0].Content.Parts[0]; textPart != nil {
		return textPart.Text, nil
	}

	return "", fmt.Errorf("unexpected content type")
}
