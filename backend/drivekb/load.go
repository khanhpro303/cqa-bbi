package drivekb

import (
	"context"
	"crypto/md5"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math"
	"unicode/utf8"

	"gorm.io/gorm"

	"github.com/vietbui/chat-quality-agent/chatmemory"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
)

const (
	vectorBatch = 20
	sweepBatch  = 200
	// loadBatch is how many due notes one query fetches.
	loadBatch = 50
	// passageBatch bounds what a long note holds in memory at a time.
	passageBatch = 50
	// giveUpAfter stops a run when this many notes in a row fail to embed, or
	// are refused by Google without a reason:
	// the service behind it is down, not the notes.
	giveUpAfter = 5
)

var errVersionChanged = coded(ErrChanged, errors.New("the note changed after the last check"))

func checksum(data []byte) string {
	sum := md5.Sum(data)
	return hex.EncodeToString(sum[:])
}

// toLoad finds notes whose current version is not loaded yet, whose tags
// grant access to someone, and whose turn it is.
func (s *Service) toLoad(ctx context.Context, src models.DriveKnowledgeSource, limit int) ([]models.DriveKnowledgeFile, error) {
	rights, err := ListRights(ctx, db.DB, src.TenantID)
	if err != nil || len(rights) == 0 {
		return nil, err
	}
	known, _ := json.Marshal(RightTags(rights))
	var files []models.DriveKnowledgeFile
	err = db.DB.WithContext(ctx).
		Where("tenant_id = ? AND is_folder = ? AND removed_at IS NULL AND tags_md5 = md5", src.TenantID, false).
		Where("loaded_md5 <> md5 OR index_key <> ?", s.indexKey).
		Where("size_bytes <= ?", int64(src.MaxFileKB)<<10).
		Where("retry_at IS NULL OR retry_at <= ?", s.now()).
		Where("JSON_OVERLAPS(access_tags, CAST(? AS JSON))", string(known)).
		Order("modified_at DESC, file_id").Limit(limit).Find(&files).Error
	return files, err
}

// load loads the due notes one by one, for at most loadRunLimit. The rest
// waits for the next run.
func (s *Service) load(ctx context.Context, src *models.DriveKnowledgeSource, client *driveClient) error {
	deadline := s.now().Add(loadRunLimit)
	failures := 0
	for {
		files, err := s.toLoad(ctx, *src, loadBatch)
		if err != nil {
			return err
		}
		if len(files) == 0 {
			return s.finishLoad(ctx, src)
		}
		for _, f := range files {
			if !s.now().Before(deadline) {
				return nil
			}
			err := s.loadFile(ctx, *src, client, f)
			if err == nil {
				failures = 0
				continue
			}
			if errors.Is(err, errLeaseLost) {
				return err
			}
			if saveErr := s.fileFailed(ctx, *src, f, err); saveErr != nil {
				return saveErr
			}
			if code := CodeOf(err); code == ErrEmbedding || code == ErrVectorStore || errors.Is(err, errUnexplained) {
				if failures++; failures >= giveUpAfter {
					return err
				}
			}
		}
	}
}

func (s *Service) finishLoad(ctx context.Context, src *models.DriveKnowledgeSource) error {
	return s.guarded(ctx, *src, func(tx *gorm.DB) error {
		if err := updateSource(tx, src.TenantID, map[string]any{"error": "", "error_count": 0}); err != nil {
			return err
		}
		// A request made while this run was working stays open.
		return tx.Model(&models.DriveKnowledgeSource{}).
			Where("tenant_id = ? AND sync_requested_at <= ?", src.TenantID, src.CheckedAt).
			Update("sync_requested_at", nil).Error
	})
}

// loadFile replaces the passages of one note. The new version is written
// next to the old one and takes over in one update, so readers always see a
// complete note. Every attempt has passage IDs of its own: cleaning up after
// one can never touch another.
func (s *Service) loadFile(ctx context.Context, src models.DriveKnowledgeSource, client *driveClient, f models.DriveKnowledgeFile) error {
	data, err := client.content(ctx, f.FileID, 0, int64(src.MaxFileKB)<<10)
	if err != nil {
		return err
	}
	if checksum(data) != f.MD5 {
		return errVersionChanged
	}
	// Tags are taken from these exact bytes, so text and rights always
	// belong to the same version.
	n := parseNote(data)
	title := noteTitle(n, f.Name)
	version := pkg.NewUUID()
	update := func(values map[string]any) error {
		return s.guarded(ctx, src, func(tx *gorm.DB) error {
			return tx.Model(&models.DriveKnowledgeFile{}).
				Where("tenant_id = ? AND file_id = ? AND md5 = ? AND removed_at IS NULL", f.TenantID, f.FileID, f.MD5).
				Updates(values).Error
		})
	}
	passages := splitPassages(n.Body)
	for start := 0; start < len(passages); start += passageBatch {
		var chunks []models.DriveKnowledgeChunk
		for i, p := range passages[start:min(start+passageBatch, len(passages))] {
			input := embedInput(title, p)
			chunk := models.DriveKnowledgeChunk{
				ID: pkg.NewUUID(), TenantID: f.TenantID, FileID: f.FileID, Version: version, Position: start + i,
				Heading: p.Heading, Content: p.Content, Tags: n.Access, EmbedHash: digest(s.embedModel, input),
			}
			if s.index != nil {
				if chunk.Vector, err = s.vectorFor(ctx, f.TenantID, chunk.EmbedHash, input); err != nil {
					return err
				}
			}
			chunks = append(chunks, chunk)
		}
		if err := s.guarded(ctx, src, func(tx *gorm.DB) error { return tx.Create(&chunks).Error }); err != nil {
			return err
		}
		if start == 0 {
			// From here on this attempt is the one worth keeping.
			if err := update(map[string]any{"attempt_version": version}); err != nil {
				return err
			}
		}
		if err := s.upsertVectors(ctx, chunks); err != nil {
			return err
		}
	}
	return update(map[string]any{
		"version": version, "attempt_version": "", "loaded_md5": f.MD5, "index_key": s.indexKey, "title": title, "loaded_at": s.now(),
		"access_tags": models.KnowledgeTagList(n.Access), "live_tags": models.KnowledgeTagList(n.Access), "tag_error": n.Err,
		"char_count": utf8.RuneCountInString(n.Body), "chunk_count": len(passages), "error": "", "retry_at": nil, "retry_count": 0,
	})
}

func embedInput(title string, p passage) string {
	if p.Heading == "" {
		return title + "\n\n" + p.Content
	}
	return title + "\n" + p.Heading + "\n\n" + p.Content
}

// vectorFor reuses the embedding of an identical passage, from an earlier
// version, a moved note or a failed attempt.
func (s *Service) vectorFor(ctx context.Context, tenantID, hash, input string) ([]byte, error) {
	var same []models.DriveKnowledgeChunk
	if err := db.DB.WithContext(ctx).Select("vector").
		Where("tenant_id = ? AND embed_hash = ? AND vector IS NOT NULL", tenantID, hash).Limit(1).Find(&same).Error; err != nil {
		return nil, err
	}
	if len(same) > 0 {
		return same[0].Vector, nil
	}
	vector, err := s.embed(ctx, tenantID, input)
	if err != nil {
		return nil, coded(ErrEmbedding, err)
	}
	return encodeVector(vector), nil
}

func (s *Service) upsertVectors(ctx context.Context, chunks []models.DriveKnowledgeChunk) error {
	if s.index == nil {
		return nil
	}
	var docs []chatmemory.VectorDoc
	for _, c := range chunks {
		vector := decodeVector(c.Vector)
		for _, tag := range c.Tags {
			docs = append(docs, chatmemory.VectorDoc{
				ID: vectorID(c.ID, tag), Vector: vector, Text: c.Content,
				Metadata: map[string]string{"tenant_id": c.TenantID, "acl": tag, "document_id": c.FileID},
			})
		}
	}
	for len(docs) > 0 {
		n := min(len(docs), vectorBatch)
		if err := s.index.Upsert(ctx, docs[:n]); err != nil {
			return coded(ErrVectorStore, err)
		}
		docs = docs[n:]
	}
	return nil
}

// vectorID gives a passage one vector per access tag, because the vector
// stores only filter on equality. It stays under Vectorize's 64 bytes.
func vectorID(chunkID, tag string) string { return chunkID + "-" + digest(tag)[:16] }

func encodeVector(v []float32) []byte {
	out := make([]byte, 0, 4*len(v))
	for _, x := range v {
		out = binary.LittleEndian.AppendUint32(out, math.Float32bits(x))
	}
	return out
}

func decodeVector(b []byte) []float32 {
	out := make([]float32, len(b)/4)
	for i := range out {
		out[i] = math.Float32frombits(binary.LittleEndian.Uint32(b[4*i:]))
	}
	return out
}

// sweep purges notes removed longer than purgeAfter ago and every passage
// that belongs to neither the current version of a note nor its unfinished
// attempt. The ledger rows go last: as long as one is left, an interrupted
// purge is due again, also for a disconnected folder. Only the lease holder
// may pick passages, because those that another worker is loading right now
// look stale too.
func (s *Service) sweep(ctx context.Context, src models.DriveKnowledgeSource) error {
	expired := s.now().Add(-purgeAfter)
	for {
		var stale []models.DriveKnowledgeChunk
		if err := s.guarded(ctx, src, func(tx *gorm.DB) error {
			return tx.Table("drive_knowledge_chunks AS c").Select("c.id, c.tags").
				Joins("LEFT JOIN drive_knowledge_files AS f ON f.tenant_id = c.tenant_id AND f.file_id = c.file_id"+
					" AND c.version IN (f.version, f.attempt_version) AND (f.removed_at IS NULL OR f.removed_at >= ?)", expired).
				Where("c.tenant_id = ? AND f.file_id IS NULL", src.TenantID).Limit(sweepBatch).Find(&stale).Error
		}); err != nil {
			return err
		}
		if len(stale) == 0 {
			break
		}
		ids := make([]string, len(stale))
		var vectors []string
		for i, c := range stale {
			ids[i] = c.ID
			for _, tag := range c.Tags {
				vectors = append(vectors, vectorID(c.ID, tag))
			}
		}
		if s.index != nil {
			for len(vectors) > 0 {
				n := min(len(vectors), vectorBatch)
				if err := s.index.Delete(ctx, vectors[:n]); err != nil {
					return err
				}
				vectors = vectors[n:]
			}
		}
		if err := s.guarded(ctx, src, func(tx *gorm.DB) error {
			return tx.Where("id IN ?", ids).Delete(&models.DriveKnowledgeChunk{}).Error
		}); err != nil {
			return err
		}
	}
	return s.guarded(ctx, src, func(tx *gorm.DB) error {
		return tx.Where("tenant_id = ? AND removed_at < ?", src.TenantID, expired).Delete(&models.DriveKnowledgeFile{}).Error
	})
}
