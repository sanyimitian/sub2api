package service

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/google/uuid"
	"github.com/shirou/gopsutil/v4/disk"
	_ "golang.org/x/image/webp"
)

const DrawingMaxImageBytes int64 = 20 << 20
const DrawingMaxUploadBytes int64 = 10 << 20
const drawingQuotaKey = "drawing_user_storage_mb"

var ErrDrawingFull = infraerrors.New(409, "DRAWING_STORAGE_FULL", "存储空间不足，需要继续生图请到图库清理空间")
var ErrDrawingBusy = infraerrors.New(409, "DRAWING_BUSY", "已有图片正在生成，请等待完成")
var ErrDrawingNotFound = infraerrors.New(404, "DRAWING_NOT_FOUND", "对话或图片不存在")

type DrawingOptions struct {
	Model        string `json:"model"`
	Ratio        string `json:"ratio"`
	Resolution   string `json:"resolution"`
	Quality      string `json:"quality"`
	Count        int    `json:"count"`
	CustomWidth  int    `json:"custom_width"`
	CustomHeight int    `json:"custom_height"`
	OutputFormat string `json:"output_format,omitempty"`
	Background   string `json:"background,omitempty"`
}

type DrawingRequest struct {
	ID             string         `json:"id"`
	ConversationID string         `json:"conversation_id"`
	APIKeyID       int64          `json:"api_key_id"`
	Mode           string         `json:"mode"`
	Prompt         string         `json:"prompt"`
	Options        DrawingOptions `json:"options"`
}

func (r *DrawingRequest) Validate() error {
	if _, err := uuid.Parse(r.ID); err != nil {
		return fmt.Errorf("无效的请求编号")
	}
	if _, err := uuid.Parse(r.ConversationID); err != nil {
		return fmt.Errorf("无效的对话编号")
	}
	r.Prompt = strings.TrimSpace(r.Prompt)
	if r.APIKeyID <= 0 || len(r.Prompt) == 0 || len([]rune(r.Prompt)) > 8000 {
		return fmt.Errorf("请选择密钥并输入 1–8000 字提示词")
	}
	if r.Mode != "generate" && r.Mode != "edit" {
		return fmt.Errorf("无效的绘图模式")
	}
	o := &r.Options
	if o.Model == "" {
		o.Model = "auto"
	}
	if o.Count < 1 || o.Count > 4 {
		return fmt.Errorf("图片数量必须为 1–4")
	}
	if o.Resolution != "1K" && o.Resolution != "2K" && o.Resolution != "4K" {
		return fmt.Errorf("分辨率必须为 1K、2K 或 4K")
	}
	if o.Quality != "auto" && o.Quality != "high" && o.Quality != "medium" && o.Quality != "low" {
		return fmt.Errorf("无效的图片质量")
	}
	switch o.OutputFormat {
	case "", "png", "jpeg", "webp":
	default:
		return fmt.Errorf("图片格式必须为 PNG、JPEG 或 WebP")
	}
	switch o.Background {
	case "", "auto", "opaque", "transparent":
	default:
		return fmt.Errorf("无效的图片背景")
	}
	if o.Background == "transparent" && o.OutputFormat == "jpeg" {
		return fmt.Errorf("透明背景请选择 PNG 或 WebP 格式")
	}
	switch o.Ratio {
	case "auto", "1:1", "3:2", "2:3", "7:4", "4:7":
	case "custom":
		if o.CustomWidth < 1 || o.CustomWidth > 20 || o.CustomHeight < 1 || o.CustomHeight > 20 {
			return fmt.Errorf("自定义比例的宽、高必须为 1–20")
		}
	default:
		return fmt.Errorf("无效的图片比例")
	}
	return nil
}

func (o DrawingOptions) Dimensions() (int, int) {
	w, h := 1, 1
	if o.Ratio == "custom" {
		w, h = o.CustomWidth, o.CustomHeight
	} else if o.Ratio != "auto" {
		_, _ = fmt.Sscanf(o.Ratio, "%d:%d", &w, &h)
	}
	if w <= 0 || h <= 0 {
		w, h = 1, 1
	}
	side := map[string]int{"1K": 1024, "2K": 2048, "4K": 4096}[o.Resolution]
	if side == 0 {
		side = 1024
	}
	if w >= h {
		return side, max(16, int(math.Round(float64(side*h)/float64(w)/16))*16)
	}
	return max(16, int(math.Round(float64(side*w)/float64(h)/16))*16), side
}

type DrawingConversation struct {
	ID        string    `json:"id"`
	Title     string    `json:"title"`
	UpdatedAt time.Time `json:"updated_at"`
}
type DrawingAsset struct {
	ID          string    `json:"id"`
	MessageID   string    `json:"message_id"`
	Kind        string    `json:"kind"`
	ContentType string    `json:"content_type"`
	ByteSize    int64     `json:"byte_size"`
	Width       int       `json:"width"`
	Height      int       `json:"height"`
	Prompt      string    `json:"prompt"`
	Model       string    `json:"model"`
	CreatedAt   time.Time `json:"created_at"`
}
type DrawingMessage struct {
	ID        string         `json:"id"`
	Seq       int64          `json:"seq"`
	Request   DrawingRequest `json:"request"`
	Model     string         `json:"model"`
	Status    string         `json:"status"`
	Error     string         `json:"error"`
	CreatedAt time.Time      `json:"created_at"`
	Assets    []DrawingAsset `json:"assets"`
}
type DrawingStorageUsage struct {
	Used                  int64   `json:"used_bytes"`
	Reserved              int64   `json:"reserved_bytes"`
	Limit                 int64   `json:"limit_bytes"`
	PerImage              int64   `json:"per_image_reservation_bytes"`
	DiskUsedPercent       float64 `json:"disk_used_percent"`
	GenerationBlocked     bool    `json:"generation_blocked"`
	GenerationBlockReason string  `json:"generation_block_reason"`
}
type DrawingImage struct {
	Data          []byte
	ContentType   string
	Width, Height int
}

// DrawingService keeps metadata in PostgreSQL and private images on the persistent
// data volume. File names are server-generated UUIDs; access always checks ownership.
type DrawingService struct {
	db         *sql.DB
	settings   SettingRepository
	dir        string
	ctx        context.Context
	cancel     context.CancelFunc
	wg         sync.WaitGroup
	diskUsage  func(context.Context, string) (*disk.UsageStat, error)
	thumbnails drawingThumbnailCache
}

func NewDrawingService(db *sql.DB, settings SettingRepository, cfg *config.Config) *DrawingService {
	ctx, cancel := context.WithCancel(context.Background())
	s := &DrawingService{db: db, settings: settings, dir: filepath.Join(cfg.Pricing.DataDir, "drawing"), ctx: ctx, cancel: cancel}
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		timer := time.NewTicker(time.Minute)
		defer timer.Stop()
		for {
			cleanup, done := context.WithTimeout(ctx, 20*time.Second)
			_ = s.cleanupFiles(cleanup, 0)
			done()
			select {
			case <-ctx.Done():
				return
			case <-timer.C:
			}
		}
	}()
	return s
}
func (s *DrawingService) ExecutionContext() context.Context {
	if s.ctx != nil {
		return s.ctx
	}
	return context.Background()
}
func (s *DrawingService) Stop() {
	if s.cancel != nil {
		s.cancel()
		s.wg.Wait()
	}
}
func (s *DrawingService) cleanupFiles(ctx context.Context, user int64) error {
	rows, err := s.db.QueryContext(ctx, `SELECT id FROM drawing_file_deletions WHERE ($1::bigint=0 OR user_id=$1) ORDER BY queued_at LIMIT 100`, user)
	if err != nil {
		return err
	}
	ids := []string{}
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, id)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	var cleanupErr error
	for _, id := range ids {
		if _, err = uuid.Parse(id); err != nil {
			cleanupErr = errors.Join(cleanupErr, err)
			continue
		}
		if err = os.Remove(filepath.Join(s.dir, id)); err != nil && !os.IsNotExist(err) {
			cleanupErr = errors.Join(cleanupErr, err)
			continue
		}
		if _, err = s.db.ExecContext(ctx, `DELETE FROM drawing_file_deletions WHERE id=$1`, id); err != nil {
			return err
		}
	}
	return cleanupErr
}
func (s *DrawingService) QuotaMB(ctx context.Context) (int64, error) {
	value, err := s.settings.GetValue(ctx, drawingQuotaKey)
	if errors.Is(err, ErrSettingNotFound) {
		return 100, nil
	}
	if err != nil {
		return 0, err
	}
	n, err := strconv.ParseInt(value, 10, 64)
	if err != nil || n < 1 || n > 102400 {
		return 0, fmt.Errorf("invalid drawing storage setting")
	}
	return n, nil
}
func (s *DrawingService) SetQuotaMB(ctx context.Context, n int64) error {
	if n < 1 || n > 102400 {
		return fmt.Errorf("容量必须为 1–102400 MB")
	}
	return s.settings.Set(ctx, drawingQuotaKey, strconv.FormatInt(n, 10))
}
func (s *DrawingService) Usage(ctx context.Context, user int64) (DrawingStorageUsage, error) {
	n, err := s.QuotaMB(ctx)
	if err != nil {
		return DrawingStorageUsage{}, err
	}
	u := DrawingStorageUsage{Limit: n << 20, PerImage: DrawingMaxImageBytes}
	u.DiskUsedPercent, err = s.drawingDiskPercent(ctx)
	if err != nil {
		u.GenerationBlocked = true
		u.GenerationBlockReason = "disk_unavailable"
	} else if u.DiskUsedPercent > DrawingDiskLimitPercent {
		u.GenerationBlocked = true
		u.GenerationBlockReason = "disk_full"
	}
	err = s.db.QueryRowContext(ctx, `SELECT COALESCE((SELECT SUM(byte_size) FROM drawing_assets WHERE user_id=$1),0)+COALESCE((SELECT SUM(byte_size) FROM drawing_file_deletions WHERE user_id=$1),0), COALESCE((SELECT SUM(reserved_bytes) FROM drawing_messages WHERE user_id=$1 AND status='processing' AND expires_at>NOW()),0)`, user).Scan(&u.Used, &u.Reserved)
	return u, err
}
func (s *DrawingService) Conversations(ctx context.Context, user int64, offset int) ([]DrawingConversation, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id,title,updated_at FROM drawing_conversations WHERE user_id=$1 ORDER BY updated_at DESC,id LIMIT 100 OFFSET $2`, user, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []DrawingConversation{}
	for rows.Next() {
		var v DrawingConversation
		if err = rows.Scan(&v.ID, &v.Title, &v.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}
func (s *DrawingService) CreateConversation(ctx context.Context, user int64) (DrawingConversation, error) {
	v := DrawingConversation{ID: uuid.NewString(), Title: "新对话"}
	err := s.db.QueryRowContext(ctx, `INSERT INTO drawing_conversations(id,user_id,title) VALUES($1,$2,$3) RETURNING updated_at`, v.ID, user, v.Title).Scan(&v.UpdatedAt)
	return v, err
}
func (s *DrawingService) DeleteConversation(ctx context.Context, user int64, id string) error {
	tx, err := s.lock(ctx, user)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var busy bool
	err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM drawing_messages WHERE user_id=$1 AND conversation_id=$2 AND status='processing' AND expires_at>NOW())`, user, id).Scan(&busy)
	if err != nil {
		return err
	}
	if busy {
		return ErrDrawingBusy
	}
	res, err := tx.ExecContext(ctx, `DELETE FROM drawing_conversations WHERE id=$1 AND user_id=$2`, id, user)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrDrawingNotFound
	}
	return tx.Commit()
}
func (s *DrawingService) Messages(ctx context.Context, user int64, id string, before int64) ([]DrawingMessage, error) {
	var exists bool
	if err := s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM drawing_conversations WHERE id=$1 AND user_id=$2)`, id, user).Scan(&exists); err != nil {
		return nil, err
	}
	if !exists {
		return nil, ErrDrawingNotFound
	}
	rows, err := s.db.QueryContext(ctx, `SELECT id,seq,request,model,CASE WHEN status='processing' AND expires_at<=NOW() THEN 'failed' ELSE status END,CASE WHEN status='processing' AND expires_at<=NOW() THEN '生成超时，请重试' ELSE error END,created_at,COALESCE((SELECT jsonb_agg(to_jsonb(a)-'user_id' ORDER BY a.created_at,a.position,a.id) FROM drawing_assets a WHERE a.user_id=$1 AND a.message_id=m.id),'[]'::jsonb) FROM drawing_messages m WHERE user_id=$1 AND conversation_id=$2 AND ($3::bigint=0 OR seq<$3) ORDER BY seq DESC LIMIT 100`, user, id, before)
	if err != nil {
		return nil, err
	}
	out := []DrawingMessage{}
	for rows.Next() {
		var m DrawingMessage
		var raw, assetsJSON []byte
		if err = rows.Scan(&m.ID, &m.Seq, &raw, &m.Model, &m.Status, &m.Error, &m.CreatedAt, &assetsJSON); err != nil {
			rows.Close()
			return nil, err
		}
		if err = json.Unmarshal(raw, &m.Request); err != nil {
			rows.Close()
			return nil, err
		}
		m.Assets = []DrawingAsset{}
		if err = json.Unmarshal(assetsJSON, &m.Assets); err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, m)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, err
	}
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out, nil
}
func (s *DrawingService) Gallery(ctx context.Context, user int64, kind string, offset int) ([]DrawingAsset, error) {
	return s.assets(ctx, user, "", kind, offset, 60)
}
func (s *DrawingService) assets(ctx context.Context, user int64, message, kind string, offset, limit int) ([]DrawingAsset, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id,COALESCE(message_id::text,''),kind,content_type,byte_size,width,height,prompt,model,created_at FROM drawing_assets WHERE user_id=$1 AND ($2='' OR message_id::text=$2) AND ($3='' OR kind=$3) ORDER BY created_at DESC,id LIMIT NULLIF($4,0) OFFSET $5`, user, message, kind, limit, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []DrawingAsset{}
	for rows.Next() {
		var a DrawingAsset
		if err = rows.Scan(&a.ID, &a.MessageID, &a.Kind, &a.ContentType, &a.ByteSize, &a.Width, &a.Height, &a.Prompt, &a.Model, &a.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}
func (s *DrawingService) Asset(ctx context.Context, user int64, id string) (string, string, error) {
	if _, err := uuid.Parse(id); err != nil {
		return "", "", ErrDrawingNotFound
	}
	var mime string
	err := s.db.QueryRowContext(ctx, `SELECT content_type FROM drawing_assets WHERE id=$1 AND user_id=$2`, id, user).Scan(&mime)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", ErrDrawingNotFound
	}
	return filepath.Join(s.dir, id), mime, err
}
func (s *DrawingService) lock(ctx context.Context, user int64) (*sql.Tx, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	var id int64
	err = tx.QueryRowContext(ctx, `SELECT id FROM users WHERE id=$1 AND deleted_at IS NULL FOR UPDATE`, user).Scan(&id)
	if err != nil {
		tx.Rollback()
		return nil, err
	}
	return tx, nil
}
func (s *DrawingService) DeleteAssets(ctx context.Context, user int64, ids []string) error {
	if len(ids) == 0 || len(ids) > 100 {
		return fmt.Errorf("请选择 1–100 张图片")
	}
	for _, id := range ids {
		if _, err := uuid.Parse(id); err != nil {
			return ErrDrawingNotFound
		}
	}
	tx, err := s.lock(ctx, user)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// Check the entire batch before deleting anything (no cross-user partial deletion).
	for _, id := range ids {
		var exists bool
		err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM drawing_assets WHERE id=$1 AND user_id=$2)`, id, user).Scan(&exists)
		if err != nil {
			return err
		}
		if !exists {
			return ErrDrawingNotFound
		}
	}
	for _, id := range ids {
		if _, err = tx.ExecContext(ctx, `DELETE FROM drawing_assets WHERE id=$1 AND user_id=$2`, id, user); err != nil {
			return err
		}
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	// Failed cleanup is retried by the worker; bytes stay charged meanwhile.
	_ = s.cleanupFiles(ctx, user)
	return nil
}

type storedDrawingRequest struct {
	DrawingRequest
	ReferenceHashes []string `json:"reference_hashes,omitempty"`
}

func drawingReferenceHashes(refs []DrawingImage) []string {
	var hashes []string
	for _, ref := range refs {
		hashes = append(hashes, fmt.Sprintf("%x", sha256.Sum256(ref.Data)))
	}
	return hashes
}

// Reserve serializes admission per user, deduplicates retries, and reserves the
// maximum accepted output bytes before making any billable upstream request.
func (s *DrawingService) Reserve(ctx context.Context, user int64, r DrawingRequest, model string, refs []DrawingImage) (bool, error) {
	if err := s.CheckDrawingDisk(ctx); err != nil {
		return false, err
	}
	quota, err := s.QuotaMB(ctx)
	if err != nil {
		return false, err
	}
	tx, err := s.lock(ctx, user)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	var old []byte
	err = tx.QueryRowContext(ctx, `SELECT request FROM drawing_messages WHERE id=$1 AND user_id=$2`, r.ID, user).Scan(&old)
	if err == nil {
		var prior storedDrawingRequest
		if err := json.Unmarshal(old, &prior); err != nil {
			return false, err
		}
		// Old requests have no hashes; new edit retries must match bytes and order.
		if prior.DrawingRequest != r || (prior.ReferenceHashes != nil && !slices.Equal(prior.ReferenceHashes, drawingReferenceHashes(refs))) {
			return false, infraerrors.New(409, "DRAWING_REQUEST_CONFLICT", "请求编号已用于其他内容")
		}
		return false, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return false, err
	}
	var exists bool
	if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM drawing_conversations WHERE id=$1 AND user_id=$2)`, r.ConversationID, user).Scan(&exists); err != nil {
		return false, err
	}
	if !exists {
		return false, ErrDrawingNotFound
	}
	if _, err = tx.ExecContext(ctx, `UPDATE drawing_messages SET status='failed',error='生成超时，请重试',reserved_bytes=0 WHERE user_id=$1 AND status='processing' AND expires_at<=NOW()`, user); err != nil {
		return false, err
	}
	var used, reserved int64
	err = tx.QueryRowContext(ctx, `SELECT COALESCE((SELECT SUM(byte_size) FROM drawing_assets WHERE user_id=$1),0)+COALESCE((SELECT SUM(byte_size) FROM drawing_file_deletions WHERE user_id=$1),0),COALESCE((SELECT SUM(reserved_bytes) FROM drawing_messages WHERE user_id=$1 AND status='processing'),0)`, user).Scan(&used, &reserved)
	if err != nil {
		return false, err
	}
	if reserved > 0 {
		return false, ErrDrawingBusy
	}
	needed := int64(r.Options.Count) * DrawingMaxImageBytes
	for _, ref := range refs {
		needed += int64(len(ref.Data))
	}
	if used+needed > quota<<20 {
		return false, ErrDrawingFull
	}
	raw, err := json.Marshal(storedDrawingRequest{DrawingRequest: r, ReferenceHashes: drawingReferenceHashes(refs)})
	if err != nil {
		return false, err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO drawing_messages(id,user_id,conversation_id,request,model,status,reserved_bytes) VALUES($1,$2,$3,$4,$5,'processing',$6)`, r.ID, user, r.ConversationID, raw, model, int64(r.Options.Count)*DrawingMaxImageBytes); err != nil {
		return false, err
	}
	files := []string{}
	committed := false
	defer func() {
		if !committed {
			for _, f := range files {
				_ = os.Remove(f)
			}
		}
	}()
	for position, ref := range refs {
		f, e := s.insertAsset(ctx, tx, user, r.ID, "reference", r.Prompt, model, ref, position)
		if e != nil {
			return false, e
		}
		files = append(files, f)
	}
	title := []rune(r.Prompt)
	if len(title) > 40 {
		title = title[:40]
	}
	_, err = tx.ExecContext(ctx, `UPDATE drawing_conversations SET title=CASE WHEN title='新对话' THEN $3 ELSE title END,updated_at=NOW() WHERE id=$1 AND user_id=$2`, r.ConversationID, user, string(title))
	if err != nil {
		return false, err
	}
	if err = tx.Commit(); err != nil {
		return false, err
	}
	committed = true
	return true, nil
}
func (s *DrawingService) insertAsset(ctx context.Context, tx *sql.Tx, user int64, msg, kind, prompt, model string, img DrawingImage, position int) (string, error) {
	if err := os.MkdirAll(s.dir, 0700); err != nil {
		return "", err
	}
	id := uuid.NewString()
	path := filepath.Join(s.dir, id)
	if err := os.WriteFile(path, img.Data, 0600); err != nil {
		_ = os.Remove(path)
		return "", err
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO drawing_assets(id,user_id,message_id,kind,content_type,byte_size,width,height,prompt,model,position) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)`, id, user, msg, kind, img.ContentType, len(img.Data), img.Width, img.Height, prompt, model, position)
	if err != nil {
		_ = os.Remove(path)
		return "", err
	}
	return path, nil
}
func (s *DrawingService) Complete(ctx context.Context, user int64, r DrawingRequest, model string, images []DrawingImage) error {
	if len(images) == 0 || len(images) > r.Options.Count {
		return fmt.Errorf("上游返回的图片数量不正确")
	}
	tx, err := s.lock(ctx, user)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var allowance int64
	err = tx.QueryRowContext(ctx, `SELECT reserved_bytes FROM drawing_messages WHERE id=$1 AND user_id=$2 AND status='processing' AND expires_at>NOW() FOR UPDATE`, r.ID, user).Scan(&allowance)
	if err != nil {
		return err
	}
	var total int64
	for _, img := range images {
		if int64(len(img.Data)) > DrawingMaxImageBytes {
			return ErrDrawingFull
		}
		total += int64(len(img.Data))
	}
	if total > allowance {
		return ErrDrawingFull
	}
	files := []string{}
	committed := false
	defer func() {
		if !committed {
			for _, f := range files {
				_ = os.Remove(f)
			}
		}
	}()
	for position, img := range images {
		f, e := s.insertAsset(ctx, tx, user, r.ID, "generated", r.Prompt, model, img, position)
		if e != nil {
			return e
		}
		files = append(files, f)
	}
	warning := ""
	if len(images) < r.Options.Count {
		warning = "部分图片生成失败，已保存成功的图片"
	}
	_, err = tx.ExecContext(ctx, `UPDATE drawing_messages SET status='completed',reserved_bytes=0,error=$3 WHERE id=$1 AND user_id=$2`, r.ID, user, warning)
	if err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	committed = true
	return nil
}
func (s *DrawingService) Fail(ctx context.Context, user int64, id, message string) error {
	if len([]rune(message)) > 1000 {
		message = string([]rune(message)[:1000])
	}
	_, err := s.db.ExecContext(ctx, `UPDATE drawing_messages SET status='failed',error=$3,reserved_bytes=0 WHERE id=$1 AND user_id=$2 AND status='processing'`, id, user, message)
	return err
}

// Bound full raster decoding independently of upload/request concurrency.
var drawingDecodeSlots = make(chan struct{}, 2)

func ParseDrawingImage(data []byte, limit int64) (DrawingImage, error) {
	img, _, err := decodeDrawingImage(data, limit)
	return img, err
}

func decodeDrawingImage(data []byte, limit int64) (DrawingImage, image.Image, error) {
	if len(data) == 0 || int64(len(data)) > limit {
		return DrawingImage{}, nil, fmt.Errorf("图片超过大小限制")
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return DrawingImage{}, nil, fmt.Errorf("仅支持 PNG、JPEG、WebP 图片")
	}
	if format != "png" && format != "jpeg" && format != "webp" {
		return DrawingImage{}, nil, fmt.Errorf("仅支持 PNG、JPEG、WebP 图片")
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || int64(cfg.Width)*int64(cfg.Height) > 64*1024*1024 {
		return DrawingImage{}, nil, fmt.Errorf("图片尺寸超出限制")
	}
	drawingDecodeSlots <- struct{}{}
	defer func() { <-drawingDecodeSlots }()
	decoded, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return DrawingImage{}, nil, fmt.Errorf("图片内容损坏或不完整")
	}
	return DrawingImage{Data: data, ContentType: "image/" + format, Width: cfg.Width, Height: cfg.Height}, decoded, nil
}
func DecodeDrawingResults(ctx context.Context, raw []byte, maxCount int) ([]DrawingImage, error) {
	var body struct {
		Data       []map[string]json.RawMessage `json:"data"`
		Candidates []struct {
			Content struct {
				Parts []struct {
					InlineData *struct {
						Data string `json:"data"`
					} `json:"inlineData"`
				} `json:"parts"`
			} `json:"content"`
		} `json:"candidates"`
	}
	if err := json.Unmarshal(raw, &body); err != nil {
		return nil, fmt.Errorf("上游未返回有效的图片结果")
	}
	out := []DrawingImage{}
	attempts := 0
	var resultErr error
	recordError := func(err error) {
		if resultErr == nil {
			resultErr = err
		}
	}
	u := NewImageResultUploader(nil, "", DrawingMaxImageBytes, nil)
	for _, item := range body.Data {
		if attempts >= maxCount {
			return out, fmt.Errorf("上游返回过多图片")
		}
		attempts++
		if len(item["b64_json"]) > int(DrawingMaxImageBytes*4/3+8) {
			recordError(fmt.Errorf("上游图片超过大小限制"))
			continue
		}
		data, _, err := u.fetchImageBytes(ctx, item)
		if err != nil {
			recordError(err)
			continue
		}
		img, err := ParseDrawingImage(data, DrawingMaxImageBytes)
		if err != nil {
			recordError(err)
			continue
		}
		out = append(out, img)
	}
	for _, c := range body.Candidates {
		for _, p := range c.Content.Parts {
			if p.InlineData != nil {
				if attempts >= maxCount {
					return out, fmt.Errorf("上游返回过多图片")
				}
				attempts++
				if len(p.InlineData.Data) > int(DrawingMaxImageBytes*4/3+4) {
					recordError(fmt.Errorf("上游图片超过大小限制"))
					continue
				}
				data, err := base64.StdEncoding.DecodeString(p.InlineData.Data)
				if err != nil {
					recordError(err)
					continue
				}
				img, err := ParseDrawingImage(data, DrawingMaxImageBytes)
				if err != nil {
					recordError(err)
					continue
				}
				out = append(out, img)
			}
		}
	}
	if len(out) == 0 && resultErr == nil {
		return nil, fmt.Errorf("上游未生成图片，请调整提示词后重试")
	}
	return out, resultErr
}
