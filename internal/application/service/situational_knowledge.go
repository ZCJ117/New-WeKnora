package service

import (
	"context"
	"encoding/json"
	"fmt"
	"path"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/models/chat"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/google/uuid"
)

// Narrow dependency interfaces keep the service unit-testable with tiny fakes.
type sksKnowledgeGetter interface {
	GetKnowledgeByID(ctx context.Context, id string) (*types.Knowledge, error)
}
type sksKBGetter interface {
	GetKnowledgeBaseByID(ctx context.Context, id string) (*types.KnowledgeBase, error)
}
type sksTextChunkLister interface {
	ListChunksByKnowledgeID(ctx context.Context, tenantID uint64, knowledgeID string) ([]*types.Chunk, error)
}
type sksChatResolver interface {
	GetChatModel(ctx context.Context, modelId string) (chat.Chat, error)
}
type sksManualCreator interface {
	CreateKnowledgeFromManual(ctx context.Context, kbID string, payload *types.ManualKnowledgePayload, channel string) (*types.Knowledge, error)
}

const (
	sksMaxContextRunes   = 6000
	sksQuestionMaxTokens = 512
	sksFormatMaxTokens   = 2048
	// sksExtractClaimLease bounds how long an extracting claim is honored before
	// another Finalize may steal it. The LLM adapter caps a single chat call at
	// 300s, so a live finalize never loses its claim; a crashed one is recovered.
	sksExtractClaimLease = 6 * time.Minute
)

// SituationalKnowledgeService drives the conversational tacit-knowledge flow.
type SituationalKnowledgeService struct {
	repo        interfaces.SituationalKnowledgeRepository
	knowledge   sksKnowledgeGetter
	kb          sksKBGetter
	chunks      sksTextChunkLister
	models      sksChatResolver
	manualMaker sksManualCreator
}

// NewSituationalKnowledgeService constructs the service.
func NewSituationalKnowledgeService(
	repo interfaces.SituationalKnowledgeRepository,
	knowledge sksKnowledgeGetter,
	kb sksKBGetter,
	chunks sksTextChunkLister,
	models sksChatResolver,
	manualMaker sksManualCreator,
) *SituationalKnowledgeService {
	return &SituationalKnowledgeService{
		repo: repo, knowledge: knowledge, kb: kb,
		chunks: chunks, models: models, manualMaker: manualMaker,
	}
}

// Start creates a session and asks the first question.
func (s *SituationalKnowledgeService) Start(
	ctx context.Context, kbID, knowledgeID string,
) (*types.SituationalSessionDTO, error) {
	knowledge, err := s.knowledge.GetKnowledgeByID(ctx, knowledgeID)
	if err != nil {
		return nil, err
	}
	if knowledge == nil || knowledge.KnowledgeBaseID != kbID {
		return nil, errors.NewNotFoundError("文档不存在")
	}
	if knowledge.ParseStatus != types.ParseStatusCompleted {
		return nil, errors.NewConflictError("文档尚未解析完成")
	}

	tenantID, _ := types.TenantIDFromContext(ctx)
	docCtx, err := s.buildDocContext(ctx, tenantID, knowledgeID)
	if err != nil {
		return nil, err
	}
	if docCtx == "" {
		return nil, errors.NewConflictError("文档无可提取内容")
	}

	kb, err := s.kb.GetKnowledgeBaseByID(ctx, kbID)
	if err != nil {
		return nil, err
	}
	if kb == nil || kb.SummaryModelID == "" {
		return nil, errors.NewServiceUnavailableError("知识库未配置对话模型")
	}
	model, err := s.models.GetChatModel(ctx, kb.SummaryModelID)
	if err != nil {
		return nil, err
	}

	question, err := s.askFirstQuestion(ctx, model, docCtx)
	if err != nil {
		return nil, err
	}

	now := time.Now()
	session := &types.SituationalKnowledgeSession{
		ID: uuid.New().String(), TenantID: tenantID,
		KnowledgeID: knowledgeID, KnowledgeBaseID: kbID,
		Status: types.SKSStatusActive, TurnCount: 1, MaxTurns: types.SKSDefaultMaxTurns,
		CreatedAt: now, UpdatedAt: now,
	}
	if err := session.SetMessages([]types.SessionMessage{
		{Role: "assistant", Content: question, Kind: types.SKSKindQuestion, Turn: 1},
	}); err != nil {
		return nil, err
	}
	if err := s.repo.Create(ctx, session); err != nil {
		return nil, err
	}
	return s.toDTO(session)
}

// Answer records the user's answer and either asks the next question or finishes.
func (s *SituationalKnowledgeService) Answer(
	ctx context.Context, kbID, knowledgeID, sessionID, answer string,
) (*types.SituationalSessionDTO, error) {
	session, err := s.loadSession(ctx, kbID, knowledgeID, sessionID)
	if err != nil {
		return nil, err
	}
	if session.Status != types.SKSStatusActive {
		return nil, errors.NewConflictError("会话已结束")
	}
	answer = strings.TrimSpace(answer)
	if answer == "" {
		return nil, errors.NewValidationError("回答不能为空")
	}
	if len([]rune(answer)) > types.SKSMaxAnswerLength {
		return nil, errors.NewValidationError("回答过长")
	}

	msgs, err := session.GetMessages()
	if err != nil {
		return nil, err
	}
	// Persist the answer before any downstream work (doc-context load, model
	// resolution, next-question call). If one of those fails, the answer is not
	// lost and the session stays active. When the previous attempt already
	// persisted an answer but died before producing the next turn, overwrite
	// that trailing answer instead of appending a duplicate.
	if n := len(msgs); n > 0 && msgs[n-1].Kind == types.SKSKindAnswer {
		msgs[n-1].Content = answer
	} else {
		msgs = append(msgs, types.SessionMessage{
			Role: "user", Content: answer, Kind: types.SKSKindAnswer, Turn: session.TurnCount,
		})
	}
	if err := session.SetMessages(msgs); err != nil {
		return nil, err
	}
	if err := s.repo.Update(ctx, session); err != nil {
		return nil, err
	}

	tenantID, _ := types.TenantIDFromContext(ctx)
	docCtx, err := s.buildDocContext(ctx, tenantID, knowledgeID)
	if err != nil {
		return nil, err
	}
	kb, err := s.kb.GetKnowledgeBaseByID(ctx, kbID)
	if err != nil {
		return nil, err
	}
	model, err := s.models.GetChatModel(ctx, kb.SummaryModelID)
	if err != nil {
		return nil, err
	}

	done := session.TurnCount >= session.MaxTurns // hard cap, independent of model
	var nextQuestion string
	if !done {
		raw, err := s.askNext(ctx, model, docCtx, msgs)
		if err != nil {
			return nil, err
		}
		var q string
		done, q = parseAnswerDecision(raw)
		nextQuestion = q
		if done {
			// model signalled completion before the cap
		}
	}

	if done || nextQuestion == "" {
		msgs = append(msgs, types.SessionMessage{Role: "assistant", Content: "情境判断知识提取完成", Kind: types.SKSKindNotice, Turn: session.TurnCount})
		session.Status = types.SKSStatusCompleted
	} else {
		session.TurnCount++
		msgs = append(msgs, types.SessionMessage{Role: "assistant", Content: nextQuestion, Kind: types.SKSKindQuestion, Turn: session.TurnCount})
	}
	if err := session.SetMessages(msgs); err != nil {
		return nil, err
	}
	if err := s.repo.Update(ctx, session); err != nil {
		return nil, err
	}
	return s.toDTO(session)
}

// Finalize summarizes the Q&A into Markdown and creates a manual knowledge entry.
func (s *SituationalKnowledgeService) Finalize(
	ctx context.Context, kbID, knowledgeID, sessionID string,
) (*types.SituationalFinalizeResult, error) {
	session, err := s.loadSession(ctx, kbID, knowledgeID, sessionID)
	if err != nil {
		return nil, err
	}
	if session.GeneratedKnowledgeID != "" {
		// Idempotent: already generated, return the existing entry.
		title := ""
		if k, kerr := s.knowledge.GetKnowledgeByID(ctx, knowledgeID); kerr == nil && k != nil {
			title = situationalTitle(k.FileName)
		}
		return &types.SituationalFinalizeResult{KnowledgeID: session.GeneratedKnowledgeID, Title: title}, nil
	}
	if session.Status != types.SKSStatusActive && session.Status != types.SKSStatusCompleted {
		return nil, errors.NewConflictError("会话状态不可生成")
	}
	prevStatus := session.Status

	// Atomically claim the session so only one caller can create the entry.
	// ClaimForExtraction also steals a stale extracting claim (a previous run
	// that crashed after claiming), so a crashed finalize never blocks retries.
	claimed, err := s.repo.ClaimForExtraction(ctx, session.TenantID, session.ID, sksExtractClaimLease)
	if err != nil {
		return nil, err
	}
	if !claimed {
		// Lost the race (or already generated). Re-read to report the true state.
		current, gerr := s.repo.GetByID(ctx, session.TenantID, session.ID)
		if gerr == nil && current != nil {
			if current.GeneratedKnowledgeID != "" {
				title := ""
				if k, kerr := s.knowledge.GetKnowledgeByID(ctx, knowledgeID); kerr == nil && k != nil {
					title = situationalTitle(k.FileName)
				}
				return &types.SituationalFinalizeResult{KnowledgeID: current.GeneratedKnowledgeID, Title: title}, nil
			}
			if current.Status == types.SKSStatusExtracting {
				return nil, errors.NewConflictError("会话正在生成中，请稍候")
			}
		}
		return nil, errors.NewConflictError("会话状态不可生成")
	}
	session.Status = types.SKSStatusExtracting

	// fail restores the pre-claim status so a transient error does not strand
	// the session in extracting; the caller can retry.
	fail := func(cause error) (*types.SituationalFinalizeResult, error) {
		session.Status = prevStatus
		session.ErrorMessage = cause.Error()
		_ = s.repo.Update(ctx, session)
		return nil, cause
	}

	knowledge, err := s.knowledge.GetKnowledgeByID(ctx, knowledgeID)
	if err != nil {
		return fail(err)
	}
	msgs, _ := session.GetMessages()

	content, err := s.buildSummary(ctx, kbID, msgs)
	if err != nil {
		// Non-fatal: fall back to a template built from the Q&A.
		content = buildTemplateSummary(msgs)
	}

	title := situationalTitle(knowledge.FileName)
	payload := &types.ManualKnowledgePayload{
		Title:      title,
		Content:    content,
		Status:     types.ManualKnowledgeStatusPublish,
		FolderPath: knowledge.FolderPath,
	}
	created, err := s.manualMaker.CreateKnowledgeFromManual(ctx, kbID, payload, types.SKSChannelSituational)
	if err != nil {
		return fail(err)
	}

	session.Status = types.SKSStatusCompleted
	session.GeneratedKnowledgeID = created.ID
	// Persist the final state with a bounded retry. A single transient write
	// failure here would otherwise leave the session claiming a generated entry
	// that the row does not record; retry a few times, then log rather than
	// discard so the failure is observable. The entry already exists, so we
	// still return success to the user.
	if uerr := s.persistFinalState(ctx, session); uerr != nil {
		logger.ErrorWithFields(ctx, uerr, map[string]interface{}{
			"session_id": session.ID, "generated_knowledge_id": created.ID,
		})
	}
	return &types.SituationalFinalizeResult{KnowledgeID: created.ID, Title: title}, nil
}

// persistFinalState writes the completed session with a small bounded retry.
func (s *SituationalKnowledgeService) persistFinalState(
	ctx context.Context, session *types.SituationalKnowledgeSession,
) error {
	var err error
	for attempt := 0; attempt < 3; attempt++ {
		if err = s.repo.Update(ctx, session); err == nil {
			return nil
		}
	}
	return err
}

// Cancel soft-deletes the session without generating anything.
func (s *SituationalKnowledgeService) Cancel(ctx context.Context, kbID, knowledgeID, sessionID string) error {
	session, err := s.loadSession(ctx, kbID, knowledgeID, sessionID)
	if err != nil {
		return err
	}
	if session.GeneratedKnowledgeID != "" {
		return errors.NewConflictError("已生成文件，无法取消")
	}
	if session.Status == types.SKSStatusExtracting {
		return errors.NewConflictError("会话正在生成中，无法取消")
	}
	session.Status = types.SKSStatusCancelled
	if err := s.repo.Update(ctx, session); err != nil {
		return err
	}
	return s.repo.SoftDelete(ctx, session.TenantID, session.ID)
}

// Get returns a session DTO (used for restore).
func (s *SituationalKnowledgeService) Get(
	ctx context.Context, kbID, knowledgeID, sessionID string,
) (*types.SituationalSessionDTO, error) {
	var session *types.SituationalKnowledgeSession
	var err error
	if sessionID != "" {
		session, err = s.loadSession(ctx, kbID, knowledgeID, sessionID)
	} else {
		tenantID, _ := types.TenantIDFromContext(ctx)
		session, err = s.repo.GetLatestByKnowledgeID(ctx, tenantID, knowledgeID)
	}
	if err != nil {
		return nil, err
	}
	if session == nil || session.KnowledgeBaseID != kbID {
		return nil, errors.NewNotFoundError("会话不存在")
	}
	return s.toDTO(session)
}

// --- internals ---------------------------------------------------------

func (s *SituationalKnowledgeService) loadSession(
	ctx context.Context, kbID, knowledgeID, sessionID string,
) (*types.SituationalKnowledgeSession, error) {
	tenantID, _ := types.TenantIDFromContext(ctx)
	session, err := s.repo.GetByID(ctx, tenantID, sessionID)
	if err != nil {
		return nil, err
	}
	if session == nil || session.KnowledgeID != knowledgeID || session.KnowledgeBaseID != kbID {
		return nil, errors.NewNotFoundError("会话不存在")
	}
	return session, nil
}

func (s *SituationalKnowledgeService) buildDocContext(
	ctx context.Context, tenantID uint64, knowledgeID string,
) (string, error) {
	chunks, err := s.chunks.ListChunksByKnowledgeID(ctx, tenantID, knowledgeID)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	for _, c := range chunks {
		if c == nil || strings.TrimSpace(c.Content) == "" {
			continue
		}
		b.WriteString(c.Content)
		b.WriteString("\n\n")
		if len([]rune(b.String())) >= sksMaxContextRunes {
			break
		}
	}
	out := strings.TrimSpace(b.String())
	if r := []rune(out); len(r) > sksMaxContextRunes {
		out = string(r[:sksMaxContextRunes])
	}
	return out, nil
}

func (s *SituationalKnowledgeService) askFirstQuestion(
	ctx context.Context, model chat.Chat, docCtx string,
) (string, error) {
	system := "你是资深老员工。基于以下文档内容，只问 1 个最能挖出隐性经验（判断依据、边界条件、踩坑经验）的问题；" +
		"不要问文档里已经写明的信息。只输出问题本身，不要编号，不要解释。"
	resp, err := model.Chat(types.WithLLMCallMetadata(ctx, "situational_first", ""), []chat.Message{
		{Role: "system", Content: system},
		{Role: "user", Content: "文档内容：\n" + docCtx},
	}, &chat.ChatOptions{Temperature: 0.5, MaxTokens: sksQuestionMaxTokens})
	if err != nil {
		return "", err
	}
	q := strings.TrimSpace(resp.Content)
	if q == "" {
		return "", errors.NewServiceUnavailableError("模型未返回问题")
	}
	return q, nil
}

func (s *SituationalKnowledgeService) askNext(
	ctx context.Context, model chat.Chat, docCtx string, history []types.SessionMessage,
) (string, error) {
	system := "你是资深老员工，正在通过追问把文档里没写的隐性经验问出来。" +
		"基于文档内容和已有问答，判断关键信息是否已经提取充分。" +
		"若已充分或再问价值不大，输出 JSON：{\"done\":true,\"question\":\"\"}；" +
		"否则输出 JSON：{\"done\":false,\"question\":\"下一个高价值问题\"}。只输出 JSON。"
	var sb strings.Builder
	sb.WriteString("文档内容：\n")
	sb.WriteString(docCtx)
	sb.WriteString("\n\n已有问答：\n")
	for _, m := range history {
		if m.Kind == types.SKSKindNotice {
			continue
		}
		sb.WriteString(m.Role)
		sb.WriteString(": ")
		sb.WriteString(m.Content)
		sb.WriteString("\n")
	}
	resp, err := model.Chat(types.WithLLMCallMetadata(ctx, "situational_next", ""), []chat.Message{
		{Role: "system", Content: system},
		{Role: "user", Content: sb.String()},
	}, &chat.ChatOptions{Temperature: 0.4, MaxTokens: sksQuestionMaxTokens})
	if err != nil {
		return "", err
	}
	return resp.Content, nil
}

func (s *SituationalKnowledgeService) buildSummary(
	ctx context.Context, kbID string, msgs []types.SessionMessage,
) (string, error) {
	kb, err := s.kb.GetKnowledgeBaseByID(ctx, kbID)
	if err != nil {
		return "", err
	}
	model, err := s.models.GetChatModel(ctx, kb.SummaryModelID)
	if err != nil {
		return "", err
	}
	system := "把下面这段围绕文档的问答整理成结构化 Markdown，只包含四个二级标题：" +
		"## 情境背景、## 关键判断、## 操作要点、## 隐性经验。内容必须来自问答，不要编造。"
	var sb strings.Builder
	for _, m := range msgs {
		if m.Kind == types.SKSKindNotice {
			continue
		}
		sb.WriteString(m.Role)
		sb.WriteString(": ")
		sb.WriteString(m.Content)
		sb.WriteString("\n")
	}
	resp, err := model.Chat(types.WithLLMCallMetadata(ctx, "situational_format", ""), []chat.Message{
		{Role: "system", Content: system},
		{Role: "user", Content: sb.String()},
	}, &chat.ChatOptions{Temperature: 0.3, MaxTokens: sksFormatMaxTokens})
	if err != nil {
		return "", err
	}
	out := strings.TrimSpace(resp.Content)
	if out == "" {
		return "", fmt.Errorf("empty summary")
	}
	return out, nil
}

func (s *SituationalKnowledgeService) toDTO(session *types.SituationalKnowledgeSession) (*types.SituationalSessionDTO, error) {
	msgs, err := session.GetMessages()
	if err != nil {
		return nil, err
	}
	return &types.SituationalSessionDTO{
		SessionID:   session.ID,
		Status:      session.Status,
		TurnCount:   session.TurnCount,
		MaxTurns:    session.MaxTurns,
		CanFinalize: session.Status == types.SKSStatusCompleted || session.TurnCount >= session.MaxTurns,
		Messages:    msgs,
	}, nil
}

// parseAnswerDecision extracts {done,question} from a model reply, tolerating
// code fences and falling back to the first line as a question.
func parseAnswerDecision(raw string) (done bool, question string) {
	cleaned := strings.TrimSpace(raw)
	cleaned = strings.TrimPrefix(cleaned, "```json")
	cleaned = strings.TrimPrefix(cleaned, "```")
	cleaned = strings.TrimSuffix(cleaned, "```")
	cleaned = strings.TrimSpace(cleaned)
	var parsed struct {
		Done     bool   `json:"done"`
		Question string `json:"question"`
	}
	if err := json.Unmarshal([]byte(cleaned), &parsed); err == nil {
		return parsed.Done, strings.TrimSpace(parsed.Question)
	}
	for _, line := range strings.Split(cleaned, "\n") {
		if t := strings.TrimSpace(line); t != "" {
			return false, t
		}
	}
	return false, ""
}

// situationalTitle strips the extension and appends the fixed suffix.
func situationalTitle(fileName string) string {
	base := strings.TrimSpace(fileName)
	if base == "" {
		return "文档情境判断知识"
	}
	stem := strings.TrimSuffix(base, path.Ext(base))
	if stem == "" {
		stem = base
	}
	return stem + "情境判断知识"
}

func buildTemplateSummary(msgs []types.SessionMessage) string {
	var b strings.Builder
	b.WriteString("## 情境背景\n\n")
	b.WriteString("## 关键判断\n\n")
	b.WriteString("## 操作要点\n\n")
	b.WriteString("## 隐性经验\n\n")
	for _, m := range msgs {
		if m.Kind == types.SKSKindAnswer {
			b.WriteString("- ")
			b.WriteString(m.Content)
			b.WriteString("\n")
		}
	}
	return b.String()
}

var _ interfaces.SituationalKnowledgeService = (*SituationalKnowledgeService)(nil)
