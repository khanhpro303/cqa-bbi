package engine

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/go-co-op/gocron/v2"
	"github.com/vietbui/chat-quality-agent/channels"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
)

// Scheduler manages periodic tasks: channel sync, job analysis, output delivery.
type Scheduler struct {
	scheduler     gocron.Scheduler
	syncEngine    *SyncEngine
	afterSyncRuns *jobRunCoordinator
	cfg           *config.Config
}

// jobRunCoordinator serializes executions of the same job while allowing
// different jobs to run concurrently. Duplicate triggers are collapsed into
// one trailing run so data synced during the active run is not missed.
type jobRunCoordinator struct {
	mu      sync.Mutex
	running map[string]*jobRunState
}

type jobRunState struct {
	pending bool
}

func newJobRunCoordinator() *jobRunCoordinator {
	return &jobRunCoordinator{running: make(map[string]*jobRunState)}
}

// Run owns the execution loop for jobID. It returns false when another owner
// is already running; in that case it records one pending rerun for the owner.
func (c *jobRunCoordinator) Run(jobID string, run func()) bool {
	c.mu.Lock()
	if state, exists := c.running[jobID]; exists {
		state.pending = true
		c.mu.Unlock()
		return false
	}
	c.running[jobID] = &jobRunState{}
	c.mu.Unlock()

	defer func() {
		if recovered := recover(); recovered != nil {
			c.mu.Lock()
			delete(c.running, jobID)
			c.mu.Unlock()
			panic(recovered)
		}
	}()

	for {
		run()

		c.mu.Lock()
		state := c.running[jobID]
		if state.pending {
			state.pending = false
			c.mu.Unlock()
			continue
		}
		delete(c.running, jobID)
		c.mu.Unlock()
		return true
	}
}

// defaultScheduler is the global scheduler instance, accessible from handlers.
var defaultScheduler *Scheduler

// SetDefaultScheduler sets the global scheduler (called once from main).
func SetDefaultScheduler(s *Scheduler) {
	defaultScheduler = s
}

// GetDefaultScheduler returns the global scheduler.
func GetDefaultScheduler() *Scheduler {
	return defaultScheduler
}

func NewScheduler(cfg *config.Config) (*Scheduler, error) {
	s, err := gocron.NewScheduler()
	if err != nil {
		return nil, err
	}

	return &Scheduler{
		scheduler:     s,
		syncEngine:    NewSyncEngine(cfg),
		afterSyncRuns: newJobRunCoordinator(),
		cfg:           cfg,
	}, nil
}

// Start begins the scheduler. Call this once at app startup.
func (s *Scheduler) Start() {
	// Internal task reminders use a durable database claim, so this lightweight
	// dispatcher can safely run on every application replica.
	_, err := s.scheduler.NewJob(
		gocron.DurationJob(time.Minute),
		gocron.NewTask(s.dispatchDongNghiepReminders),
		gocron.WithName("dispatch-dong-nghiep-reminders"),
		gocron.WithSingletonMode(gocron.LimitModeReschedule),
	)
	if err != nil {
		log.Printf("[scheduler] failed to create Đồng nghiệp reminder dispatcher: %v", err)
	}
	// Reminders of work the bot recorded: same claims, own job, so that neither
	// kind waits for the other's messages.
	_, err = s.scheduler.NewJob(
		gocron.DurationJob(time.Minute),
		gocron.NewTask(s.dispatchInternalWorkDeadlines),
		gocron.WithName("dispatch-internal-work-deadlines"),
		gocron.WithSingletonMode(gocron.LimitModeReschedule),
	)
	if err != nil {
		log.Printf("[scheduler] failed to create internal work deadline dispatcher: %v", err)
	}

	// Check channels for sync every 5 minutes (per-channel interval in metadata)
	_, err = s.scheduler.NewJob(
		gocron.DurationJob(5*time.Minute),
		gocron.NewTask(s.syncAllChannelsTask),
		gocron.WithName("sync-all-channels"),
	)
	if err != nil {
		log.Printf("[scheduler] failed to create sync job: %v", err)
	}

	// Label changes do not necessarily add a message, so observe them on their
	// own one-minute dispatcher; each Page becomes due every five minutes.
	_, err = s.scheduler.NewJob(
		gocron.DurationJob(time.Minute),
		gocron.NewTask(s.syncMessengerLabelsTask),
		gocron.WithName("sync-messenger-labels"),
	)
	if err != nil {
		log.Printf("[scheduler] failed to create Messenger label sync job: %v", err)
	}

	// Pancake tag reconcile: each enabled Page is scanned every six hours
	// (full scan daily) to repair events the realtime socket missed.
	_, err = s.scheduler.NewJob(
		gocron.DurationJob(time.Minute),
		gocron.NewTask(s.reconcilePancakeLabelsTask),
		gocron.WithName("reconcile-pancake-labels"),
		gocron.WithSingletonMode(gocron.LimitModeReschedule),
	)
	if err != nil {
		log.Printf("[scheduler] failed to create Pancake label reconcile job: %v", err)
	}

	// Cleanup old sync activity logs daily (keep success 90d, error 180d)
	_, err = s.scheduler.NewJob(
		gocron.DurationJob(24*time.Hour),
		gocron.NewTask(func() {
			CleanupOldSyncLogs(90, 180)
		}),
		gocron.WithName("cleanup-sync-logs"),
	)
	if err != nil {
		log.Printf("[scheduler] failed to create cleanup job: %v", err)
	}

	// Drafts of emails to customers that nobody agreed to, with their files
	_, err = s.scheduler.NewJob(
		gocron.DurationJob(time.Hour),
		gocron.NewTask(func() { CleanupCustomerEmails(time.Now()) }),
		gocron.WithName("cleanup-customer-emails"),
	)
	if err != nil {
		log.Printf("[scheduler] failed to create customer email cleanup job: %v", err)
	}

	// Cleanup old Astra DB chat history daily (keep N days retention)
	_, err = s.scheduler.NewJob(
		gocron.DurationJob(24*time.Hour),
		gocron.NewTask(s.cleanupAstraDBChatHistory),
		gocron.WithName("cleanup-astradb-chat-history"),
	)
	if err != nil {
		log.Printf("[scheduler] failed to create Astra DB cleanup job: %v", err)
	}

	// Load and schedule cron-based analysis jobs
	s.loadCronJobs()

	// Load and schedule CRM campaign segment jobs
	s.loadCampaignJobs()

	// Safety net: mark any stuck "running" jobs as failed on startup
	cleanupStuckRuns()

	s.scheduler.Start()
	log.Println("[scheduler] started")
}

// cleanupStuckRuns marks any job_runs stuck in "running" status as failed.
// This happens when the app crashes or restarts while a job is processing.
func cleanupStuckRuns() {
	// On startup, any "running" job is stuck because the goroutine died with the previous process
	var stuckRuns []models.JobRun
	if err := db.DB.Where("status = ?", "running").Find(&stuckRuns).Error; err != nil {
		log.Printf("[scheduler] error querying stuck runs: %v", err)
		return
	}
	for _, run := range stuckRuns {
		now := time.Now()
		if err := db.DB.Model(&run).Updates(map[string]interface{}{
			"status":        "failed",
			"finished_at":   &now,
			"error_message": "Job bị gián đoạn do hệ thống khởi động lại. Vui lòng chạy lại.",
		}).Error; err != nil {
			log.Printf("[scheduler] error marking stuck run %s as failed: %v", run.ID, err)
		} else {
			log.Printf("[scheduler] marked stuck run %s as failed (started: %v)", run.ID, run.StartedAt)
		}
	}
	if len(stuckRuns) > 0 {
		log.Printf("[scheduler] cleaned up %d stuck job runs", len(stuckRuns))
	}
}

// Stop gracefully shuts down the scheduler.
func (s *Scheduler) Stop() {
	if err := s.scheduler.Shutdown(); err != nil {
		log.Printf("[scheduler] shutdown error: %v", err)
	}
	log.Println("[scheduler] stopped")
}

// pancakeSyncTime bounds the turn of a channel read through Pancake, whose pace
// is slow: a shop with a week of many conversations leaves time for the others
// and goes on at its next turn.
const pancakeSyncTime = 3 * time.Minute

func (s *Scheduler) syncDue(ctx context.Context, channel models.Channel) error {
	if channels.IsPancake(channel.ChannelType) {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, pancakeSyncTime)
		defer cancel()
	}
	return s.syncEngine.SyncChannel(ctx, channel)
}

func (s *Scheduler) syncAllChannelsTask() {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()

	var chans []models.Channel
	db.DB.Where("is_active = true").Find(&chans)

	now := time.Now()
	synced := 0
	for _, ch := range chans {
		if channels.IsExternallyManagedImport(ch.ChannelType) {
			continue
		}

		// Check per-channel sync interval from metadata
		interval := 15 // default 15 minutes
		if ch.Metadata != "" {
			var meta map[string]interface{}
			if json.Unmarshal([]byte(ch.Metadata), &meta) == nil {
				if si, ok := meta["sync_interval"]; ok {
					if v, ok := si.(float64); ok && v > 0 {
						interval = int(v)
					}
				}
			}
		}

		// Skip if last sync was too recent
		if ch.LastSyncAt != nil {
			elapsed := now.Sub(*ch.LastSyncAt)
			if elapsed < time.Duration(interval)*time.Minute {
				continue
			}
		}
		// A sync that failed before reading the conversation list keeps
		// last_sync_at so its window is retried; back off by the same
		// interval from the failed attempt instead of every tick.
		if ch.LastSyncStatus == "error" && now.Sub(ch.UpdatedAt) < time.Duration(interval)*time.Minute {
			continue
		}

		if err := s.syncDue(ctx, ch); err != nil {
			log.Printf("[scheduler] sync channel %s failed: %v", ch.Name, err)
		} else {
			synced++
		}
	}
	if synced > 0 {
		log.Printf("[scheduler] synced %d/%d channels", synced, len(chans))
	}
}

// tenantTimezone returns the timezone configured for a tenant, defaulting to Asia/Ho_Chi_Minh.
func tenantTimezone(tenantID string) string {
	var setting models.AppSetting
	db.DB.Where("tenant_id = ? AND setting_key = 'timezone'", tenantID).First(&setting)
	if setting.ValuePlain != "" {
		return setting.ValuePlain
	}
	return "Asia/Ho_Chi_Minh"
}

// TenantTimezone is tenantTimezone for other packages.
func TenantTimezone(tenantID string) string { return tenantTimezone(tenantID) }

// loadCronJobs loads active jobs with cron schedules and registers them.
func (s *Scheduler) loadCronJobs() {
	var jobs []models.Job
	db.DB.Where("is_active = true AND schedule_type = 'cron' AND schedule_cron != ''").Find(&jobs)

	for _, job := range jobs {
		j := job // capture
		tz := tenantTimezone(j.TenantID)
		cronExpr := fmt.Sprintf("TZ=%s %s", tz, j.ScheduleCron)
		_, err := s.scheduler.NewJob(
			gocron.CronJob(cronExpr, false),
			gocron.NewTask(func() {
				log.Printf("[scheduler] running analysis job %s (%s)", j.Name, j.ID)
				analyzer := NewAnalyzer(s.cfg)
				ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
				defer cancel()
				if _, err := analyzer.RunJob(ctx, j); err != nil {
					log.Printf("[scheduler] job %s failed: %v", j.Name, err)
				}
			}),
			gocron.WithName("job-"+j.ID),
		)
		if err != nil {
			log.Printf("[scheduler] failed to schedule job %s: %v", j.Name, err)
		}
	}

	log.Printf("[scheduler] loaded %d cron jobs", len(jobs))
}

// ReloadJobs removes all cron analysis jobs and reloads from DB.
// Call this after creating, updating, or deleting a job.
func (s *Scheduler) ReloadJobs() {
	// Remove existing cron analysis jobs
	jobs := s.scheduler.Jobs()
	for _, j := range jobs {
		if len(j.Name()) > 4 && j.Name()[:4] == "job-" {
			if err := s.scheduler.RemoveJob(j.ID()); err != nil {
				log.Printf("[scheduler] error removing job %s: %v", j.Name(), err)
			}
		}
	}
	// Reload from DB
	s.loadCronJobs()
	log.Println("[scheduler] cron jobs reloaded")
}

// TriggerAfterSyncJobs triggers all active after_sync jobs for a tenant+channel.
func (s *Scheduler) TriggerAfterSyncJobs(tenantID, channelID string) {
	var jobs []models.Job
	if err := db.DB.Where("tenant_id = ? AND is_active = true AND schedule_type = 'after_sync'",
		tenantID).Find(&jobs).Error; err != nil {
		log.Printf("[scheduler] error querying after_sync jobs: %v", err)
		return
	}

	for _, job := range jobs {
		// Check if this job uses the synced channel
		var channelIDs []string
		if err := json.Unmarshal([]byte(job.InputChannelIDs), &channelIDs); err != nil {
			continue
		}
		found := false
		for _, id := range channelIDs {
			if id == channelID {
				found = true
				break
			}
		}
		if !found {
			continue
		}

		j := job // capture
		log.Printf("[scheduler] after-sync trigger: job=%s tenant=%s channel=%s", j.Name, tenantID, channelID)
		go func() {
			defer func() {
				if r := recover(); r != nil {
					log.Printf("[security] panic in after-sync job %s: %v", j.Name, r)
				}
			}()
			started := s.afterSyncRuns.Run(j.ID, func() {
				analyzer := NewAnalyzer(s.cfg)
				ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
				defer cancel()
				if _, err := analyzer.RunJob(ctx, j); err != nil {
					log.Printf("[scheduler] after-sync job %s failed: %v", j.Name, err)
				}
			})
			if !started {
				log.Printf("[scheduler] coalesced duplicate after-sync trigger for job %s", j.Name)
			}
		}()
	}
}

// SyncEngine returns the sync engine for manual trigger.
func (s *Scheduler) SyncEngine() *SyncEngine {
	return s.syncEngine
}

// cleanupAstraDBChatHistory removes old raw chat turns from Astra DB daily.
// Rows written by SaveChatMessage keep their time in metadata.created_at
// (unix seconds); a top-level created_at is matched too for older rows.
// deleteMany removes a limited number of documents per call and reports
// status.moreData, so it is called until nothing is left.
func (s *Scheduler) cleanupAstraDBChatHistory() {
	if s.cfg.AstraDBAPIEndpoint == "" || s.cfg.AstraDBToken == "" || s.cfg.AstraDBCollection == "" {
		return
	}

	retentionDays := s.cfg.ChatbotHistoryRetentionDays
	if retentionDays <= 0 {
		retentionDays = 30 // fallback
	}
	cutoff := time.Now().AddDate(0, 0, -retentionDays).Unix()

	keyspace := s.cfg.AstraDBKeyspace
	if keyspace == "" {
		keyspace = "default_keyspace"
	}
	url := fmt.Sprintf("%s/api/json/v1/%s/%s", strings.TrimRight(s.cfg.AstraDBAPIEndpoint, "/"), keyspace, s.cfg.AstraDBCollection)

	deleted, err := astraDeleteOlderThan(url, s.cfg.AstraDBToken, cutoff)
	if err != nil {
		log.Printf("[scheduler] Astra DB chat history cleanup stopped after %d deletions: %v", deleted, err)
		return
	}
	log.Printf("[scheduler] Astra DB chat history cleanup removed %d documents older than %d days (cutoff: %v)", deleted, retentionDays, time.Unix(cutoff, 0))
}

// astraDeleteOlderThan runs deleteMany on url until no matching document is
// left and returns how many were removed.
func astraDeleteOlderThan(url, token string, cutoff int64) (int, error) {
	body, err := json.Marshal(map[string]interface{}{
		"deleteMany": map[string]interface{}{
			"filter": map[string]interface{}{
				"$or": []interface{}{
					map[string]interface{}{"metadata.created_at": map[string]interface{}{"$lt": cutoff}},
					map[string]interface{}{"created_at": map[string]interface{}{"$lt": cutoff}},
				},
			},
		},
	})
	if err != nil {
		return 0, err
	}
	client := &http.Client{Timeout: 50 * time.Second}
	total := 0
	for i := 0; i < 1000; i++ {
		ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
		if err != nil {
			cancel()
			return total, err
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Token", token)
		resp, err := client.Do(req)
		if err != nil {
			cancel()
			return total, err
		}
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		resp.Body.Close()
		cancel()
		if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated {
			return total, fmt.Errorf("status %d: %s", resp.StatusCode, string(raw))
		}
		var out struct {
			Status struct {
				DeletedCount int  `json:"deletedCount"`
				MoreData     bool `json:"moreData"`
			} `json:"status"`
			Errors []struct {
				Message string `json:"message"`
			} `json:"errors"`
		}
		if err := json.Unmarshal(raw, &out); err != nil {
			return total, fmt.Errorf("decode response: %w", err)
		}
		if len(out.Errors) > 0 {
			return total, fmt.Errorf("astra error: %s", out.Errors[0].Message)
		}
		if out.Status.DeletedCount > 0 {
			total += out.Status.DeletedCount
		}
		if !out.Status.MoreData {
			return total, nil
		}
	}
	return total, nil
}
