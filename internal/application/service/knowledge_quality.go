package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/quality"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/hibiken/asynq"
)

// KnowledgeQualityService evaluates document quality from stored snapshots and
// serves the quality APIs. It is both an asynq task handler (Handle) and the
// interfaces.KnowledgeQualityService implementation.
type KnowledgeQualityService struct {
	knowledgeRepo interfaces.KnowledgeRepository
	kbRepo        interfaces.KnowledgeBaseRepository
	qualityRepo   interfaces.KnowledgeQualityRepository
	taskEnqueuer  interfaces.TaskEnqueuer
	spanTracker   SpanTracker
}

// NewKnowledgeQualityService constructs the service.
func NewKnowledgeQualityService(
	knowledgeRepo interfaces.KnowledgeRepository,
	kbRepo interfaces.KnowledgeBaseRepository,
	qualityRepo interfaces.KnowledgeQualityRepository,
	taskEnqueuer interfaces.TaskEnqueuer,
	spanTracker SpanTracker,
) *KnowledgeQualityService {
	return &KnowledgeQualityService{
		knowledgeRepo: knowledgeRepo,
		kbRepo:        kbRepo,
		qualityRepo:   qualityRepo,
		taskEnqueuer:  taskEnqueuer,
		spanTracker:   spanTracker,
	}
}

func (s *KnowledgeQualityService) tracker() SpanTracker {
	if s.spanTracker == nil {
		return noopSpanTracker{}
	}
	return s.spanTracker
}

// Handle implements the TypeKnowledgeQuality asynq task.
func (s *KnowledgeQualityService) Handle(ctx context.Context, task *asynq.Task) error {
	var payload types.KnowledgeQualityPayload
	if err := json.Unmarshal(task.Payload(), &payload); err != nil {
		return fmt.Errorf("unmarshal knowledge quality payload: %w", err)
	}
	ctx = types.WithExecutionTenant(ctx, payload.TenantID)
	return s.evaluate(ctx, payload.TenantID, payload.KnowledgeID, payload.KnowledgeBaseID, payload.Attempt)
}

// evaluate loads the snapshot, infers the doc type, runs the rules and writes
// the report. It is best-effort: a missing snapshot yields an "unknown" row
// rather than an error.
func (s *KnowledgeQualityService) evaluate(
	ctx context.Context, tenantID uint64, knowledgeID, kbID string, attempt int,
) error {
	if attemptSuperseded(ctx, s.tracker(), knowledgeID, attempt) {
		logger.Infof(ctx, "[Quality] skip superseded attempt for %s", knowledgeID)
		return nil
	}

	knowledge, err := s.knowledgeRepo.GetKnowledgeByIDOnly(ctx, knowledgeID)
	if err != nil {
		if errors.Is(err, repository.ErrKnowledgeNotFound) {
			return nil
		}
		return fmt.Errorf("get knowledge for quality: %w", err)
	}
	if knowledge == nil {
		return nil
	}
	if kbID == "" {
		kbID = knowledge.KnowledgeBaseID
	}
	kb, err := s.kbRepo.GetKnowledgeBaseByID(ctx, kbID)
	if err != nil {
		if errors.Is(err, repository.ErrKnowledgeBaseNotFound) {
			return nil
		}
		return fmt.Errorf("get knowledge base for quality: %w", err)
	}
	if kb == nil {
		return nil
	}

	report, err := s.qualityRepo.GetByKnowledgeID(ctx, knowledgeID)
	if err != nil {
		return fmt.Errorf("load quality report: %w", err)
	}
	if report == nil || report.Snapshot == nil {
		// No snapshot: record "unknown" so the UI shows a checked-but-incomplete
		// state. Recheck triggers a reparse to produce a snapshot.
		return s.qualityRepo.UpsertReport(ctx, &types.KnowledgeQualityReport{
			TenantID: tenantID, KnowledgeID: knowledgeID, KnowledgeBaseID: kbID,
			Status: types.QualityStatusUnknown, CheckedAt: time.Now(),
			RulesetVersion: quality.RulesetVersion,
		})
	}

	docType, source := resolveQualityDocType(knowledge, report.Snapshot)

	cfg := kb.QualityConfig
	var requiredSections map[string][]string
	var requiredMeta []string
	if cfg != nil {
		requiredSections = cfg.RequiredSections
		requiredMeta = cfg.RequiredMetadata
	}

	res := quality.Evaluate(report.Snapshot, quality.EvalInput{
		DocType:          docType,
		DocTypeSource:    source,
		RequiredSections: requiredSections,
		RequiredMetadata: requiredMeta,
		FallbackTitle:    knowledge.Title,
		RulesetVersion:   quality.RulesetVersion,
		Now:              time.Now(),
	})

	return s.qualityRepo.UpsertReport(ctx, &types.KnowledgeQualityReport{
		TenantID: tenantID, KnowledgeID: knowledgeID, KnowledgeBaseID: kbID,
		Status: res.Status, Score: res.Score,
		DocType: res.DocType, DocTypeSource: res.DocTypeSource,
		ErrorCount: res.ErrorCount, WarningCount: res.WarningCount,
		Issues: res.Issues, RulesetVersion: res.RulesetVersion, CheckedAt: time.Now(),
	})
}

// resolveQualityDocType prefers the type already resolved on the report, then
// the model-set Profile.DocType, then infers from the snapshot + metadata + title.
func resolveQualityDocType(knowledge *types.Knowledge, outline *types.Outline) (string, string) {
	userType := customMetadataString(knowledge.CustomMetadata, "type")
	modelType := ""
	if knowledge.Profile != nil {
		modelType = knowledge.Profile.DocType
	}
	return quality.InferDocType(outline, quality.InferInput{
		UserType: userType, ModelType: modelType, Title: knowledge.Title,
	})
}

// GetKnowledgeQuality returns the current report (nil when never checked).
func (s *KnowledgeQualityService) GetKnowledgeQuality(
	ctx context.Context, knowledgeID string,
) (*types.KnowledgeQualityReport, error) {
	return s.qualityRepo.GetByKnowledgeID(ctx, knowledgeID)
}

// RecheckKnowledgeQuality enqueues a fresh evaluation.
func (s *KnowledgeQualityService) RecheckKnowledgeQuality(ctx context.Context, knowledgeID string) error {
	knowledge, err := s.knowledgeRepo.GetKnowledgeByIDOnly(ctx, knowledgeID)
	if err != nil {
		if errors.Is(err, repository.ErrKnowledgeNotFound) {
			return nil
		}
		return err
	}
	if knowledge == nil {
		return nil
	}
	return s.enqueue(ctx, knowledge.TenantID, knowledgeID, knowledge.KnowledgeBaseID, "recheck")
}

// GetKnowledgeBaseQualityOverview aggregates status distribution and top issues.
func (s *KnowledgeQualityService) GetKnowledgeBaseQualityOverview(
	ctx context.Context, kbID string,
) (*types.KnowledgeBaseQualityOverview, error) {
	counts, err := s.qualityRepo.CountByStatus(ctx, kbID)
	if err != nil {
		return nil, err
	}
	reports, err := s.qualityRepo.ListByKB(ctx, kbID, types.QualityReportFilter{})
	if err != nil {
		return nil, err
	}
	overview := &types.KnowledgeBaseQualityOverview{
		Pass:       counts[types.QualityStatusPass],
		Warn:       counts[types.QualityStatusWarn],
		Fail:       counts[types.QualityStatusFail],
		ByCategory: map[string]int{},
		GateMode:   "advisory",
	}
	// "unknown" rows are checked-but-incomplete: they must not inflate the
	// denominator (PassRate = Pass/Checked over pass+warn+fail only).
	overview.Checked = overview.Pass + overview.Warn + overview.Fail
	issueCount := map[string]int{}
	for _, r := range reports {
		for _, iss := range r.Issues {
			overview.ByCategory[iss.Category]++
			issueCount[iss.Code]++
		}
	}
	// total/unchecked come from the knowledge count for the KB.
	if kb, err := s.kbRepo.GetKnowledgeBaseByID(ctx, kbID); err == nil && kb != nil {
		overview.GateMode = kb.QualityConfig.EffectiveGateMode()
		// CountKnowledgeByKnowledgeBaseID needs the tenant; the report rows
		// already carry it, so prefer the KB's tenant for a consistent scope.
		if total, cerr := s.knowledgeRepo.CountKnowledgeByKnowledgeBaseID(ctx, kb.TenantID, kbID); cerr == nil {
			overview.Total = int(total)
			overview.Unchecked = overview.Total - overview.Checked
			if overview.Unchecked < 0 {
				overview.Unchecked = 0
			}
		}
	}
	if overview.Checked > 0 {
		overview.PassRate = float64(overview.Pass) / float64(overview.Checked)
	}
	for code, n := range issueCount {
		overview.TopIssues = append(overview.TopIssues, types.NamedCount{Name: code, Count: n})
	}
	sort.Slice(overview.TopIssues, func(i, j int) bool {
		return overview.TopIssues[i].Count > overview.TopIssues[j].Count
	})
	if len(overview.TopIssues) > 5 {
		overview.TopIssues = overview.TopIssues[:5]
	}
	return overview, nil
}

// ListQualityReports returns reports for a KB under a filter.
func (s *KnowledgeQualityService) ListQualityReports(
	ctx context.Context, kbID string, filter types.QualityReportFilter,
) ([]*types.KnowledgeQualityReport, error) {
	return s.qualityRepo.ListByKB(ctx, kbID, filter)
}

// RecheckKnowledgeBaseQuality enqueues evaluation for the given documents, or
// every document when ids is empty. Documents with a snapshot get a fast
// re-evaluate; those without get a reparse to produce one. Returns the number
// enqueued.
func (s *KnowledgeQualityService) RecheckKnowledgeBaseQuality(
	ctx context.Context, kbID string, ids []string,
) (int, error) {
	kb, err := s.kbRepo.GetKnowledgeBaseByID(ctx, kbID)
	if err != nil {
		if errors.Is(err, repository.ErrKnowledgeBaseNotFound) {
			return 0, nil
		}
		return 0, err
	}
	if kb == nil {
		return 0, nil
	}
	if len(ids) == 0 {
		listed, err := s.knowledgeRepo.ListKnowledgeByKnowledgeBaseID(ctx, kb.TenantID, kbID)
		if err != nil {
			return 0, err
		}
		for _, k := range listed {
			ids = append(ids, k.ID)
		}
	}
	enqueued := 0
	var reparseIDs []string
	for _, id := range ids {
		report, err := s.qualityRepo.GetByKnowledgeID(ctx, id)
		if err != nil {
			continue
		}
		if report != nil && report.Snapshot != nil {
			if err := s.enqueue(ctx, kb.TenantID, id, kbID, "recheck"); err == nil {
				enqueued++
			}
		} else {
			reparseIDs = append(reparseIDs, id)
		}
	}
	if len(reparseIDs) > 0 {
		for _, batch := range chunkStrings(reparseIDs, reparseBatchSize) {
			n, err := s.enqueueReparse(ctx, kb.TenantID, kbID, batch)
			if err != nil {
				return enqueued, err
			}
			enqueued += n
		}
	}
	return enqueued, nil
}

// reparseBatchSize caps how many knowledge ids ride in one reparse task so a
// large KB does not produce a single giant task.
const reparseBatchSize = 100

// chunkStrings splits ids into consecutive slices of at most size elements.
func chunkStrings(ids []string, size int) [][]string {
	if size <= 0 {
		return [][]string{ids}
	}
	var out [][]string
	for len(ids) > size {
		out = append(out, ids[:size])
		ids = ids[size:]
	}
	if len(ids) > 0 {
		out = append(out, ids)
	}
	return out
}

func (s *KnowledgeQualityService) enqueue(
	ctx context.Context, tenantID uint64, knowledgeID, kbID, reason string,
) error {
	if s.taskEnqueuer == nil {
		return nil
	}
	payload := types.KnowledgeQualityPayload{
		TenantID: tenantID, KnowledgeID: knowledgeID, KnowledgeBaseID: kbID, Reason: reason,
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	task := asynq.NewTask(types.TypeKnowledgeQuality, body,
		asynq.Queue(types.QueueSummary), asynq.MaxRetry(2), asynq.Timeout(2*time.Minute))
	_, err = s.taskEnqueuer.Enqueue(task)
	return err
}

// enqueueReparse reuses the existing batch-reparse task to regenerate snapshots
// for documents that never had one.
func (s *KnowledgeQualityService) enqueueReparse(
	ctx context.Context, tenantID uint64, kbID string, ids []string,
) (int, error) {
	if s.taskEnqueuer == nil {
		return 0, nil
	}
	payload := types.KnowledgeListReparsePayload{
		TenantID: tenantID, KnowledgeBaseID: kbID, KnowledgeIDs: ids,
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return 0, err
	}
	task := asynq.NewTask(types.TypeKnowledgeListReparse, body, reparseTaskOpts()...)
	if _, err := s.taskEnqueuer.Enqueue(task); err != nil {
		return 0, err
	}
	return len(ids), nil
}

// reparseTaskOpts mirrors the canonical reparse producer
// (internal/handler/knowledge.go:285): maintenance queue, 3 retries, 1h timeout.
func reparseTaskOpts() []asynq.Option {
	return []asynq.Option{
		asynq.Queue(types.QueueMaintenance),
		asynq.MaxRetry(3),
		asynq.Timeout(time.Hour),
	}
}

// customMetadataString reads a top-level string field from CustomMetadata.
func customMetadataString(meta types.JSON, key string) string {
	if len(meta) == 0 {
		return ""
	}
	var m map[string]any
	if err := json.Unmarshal(meta, &m); err != nil {
		return ""
	}
	if v, ok := m[key].(string); ok {
		return v
	}
	return ""
}

// customMetadataTypeChanged reports whether the `type` key differs between two
// CustomMetadata blobs (nil/empty new means "no change").
func customMetadataTypeChanged(oldMeta, newMeta types.JSON) bool {
	if len(newMeta) == 0 {
		return false
	}
	return customMetadataString(oldMeta, "type") != customMetadataString(newMeta, "type")
}

// CustomMetadataTypeChanged is the exported wrapper for handler use.
func CustomMetadataTypeChanged(oldMeta, newMeta types.JSON) bool {
	return customMetadataTypeChanged(oldMeta, newMeta)
}
