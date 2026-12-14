package service

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/Wei-Shaw/sub2api/internal/config"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/google/uuid"
	"github.com/shirou/gopsutil/v4/disk"
	_ "golang.org/x/image/webp"
)

const (
	SupportMaxImageBytes  = 5 << 20
	SupportUserImageBytes = 100 << 20
	SupportMaxDiskPercent = 93
	SupportPageSize       = 50
	// Separate advisory lock namespaces; all writers lock conversation then quota.
	supportConversationLock = 73191
	supportQuotaLock        = 73192
)

var (
	ErrSupportNotFound = infraerrors.New(404, "SUPPORT_NOT_FOUND", "客服会话或图片不存在，图片可能已过期")
	ErrSupportFull     = infraerrors.New(409, "SUPPORT_STORAGE_FULL", "客服图片空间不足，请使用文字联系管理员")
	ErrSupportBusy     = infraerrors.New(409, "SUPPORT_BUSY", "这条消息正在处理，请稍后重试")
	ErrSupportInvalid  = infraerrors.New(400, "SUPPORT_INVALID", "请输入 1–4000 字文字，或上传不超过 5 MB 的 PNG、JPEG、WebP 图片（最多 1200 万像素）")
	ErrSupportConflict = infraerrors.New(409, "SUPPORT_REQUEST_CONFLICT", "消息编号已使用，请重新发送")
)

type SupportAdminSender struct {
	ID    int64  `json:"id"`
	Email string `json:"email,omitempty"`
}

type SupportMessage struct {
	ID          int64               `json:"id"`
	FromAdmin   bool                `json:"from_admin"`
	AdminSender *SupportAdminSender `json:"admin_sender,omitempty"`
	Text        string              `json:"text"`
	HasImage    bool                `json:"has_image"`
	ImageID     string              `json:"image_id"`
	CreatedAt   time.Time           `json:"created_at"`
}
type SupportConversation struct {
	UserID        int64     `json:"user_id"`
	Email         string    `json:"email"`
	LastMessageID int64     `json:"last_message_id"`
	LastMessageAt time.Time `json:"last_message_at"`
	Preview       string    `json:"preview"`
	HasImage      bool      `json:"has_image"`
	Unread        int64     `json:"unread"`
}
type SupportPage struct {
	Items   []SupportMessage `json:"items"`
	HasMore bool             `json:"has_more"`
}
type SupportInbox struct {
	Items   []SupportConversation `json:"items"`
	HasMore bool                  `json:"has_more"`
}
type SupportUnread struct {
	Count    int64 `json:"count"`
	LatestID int64 `json:"latest_id"`
}
type SupportImage struct {
	Data        []byte
	ContentType string
}

type SupportPresenceCache interface {
	Touch(ctx context.Context, userID int64) error
	Online(ctx context.Context, userID int64) (bool, error)
}

type SupportService struct {
	db        *sql.DB
	presence  SupportPresenceCache
	dir       string
	cancel    context.CancelFunc
	wg        sync.WaitGroup
	diskUsage func(context.Context, string) (*disk.UsageStat, error)
}

func NewSupportService(db *sql.DB, cfg *config.Config, presence SupportPresenceCache) *SupportService {
	ctx, cancel := context.WithCancel(context.Background())
	s := &SupportService{db: db, presence: presence, dir: filepath.Join(cfg.Pricing.DataDir, "support"), cancel: cancel, diskUsage: disk.UsageWithContext}
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		ticker := time.NewTicker(time.Minute)
		defer ticker.Stop()
		for {
			cleanupCtx, stop := context.WithTimeout(ctx, 45*time.Second)
			if err := s.Cleanup(cleanupCtx); err != nil && ctx.Err() == nil {
				slog.Error("support image cleanup failed", "error", err)
			}
			stop()
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
	return s
}
func (s *SupportService) Stop() {
	if s.cancel != nil {
		s.cancel()
		s.wg.Wait()
	}
}

func ParseSupportImage(data []byte) (*SupportImage, error) {
	if len(data) == 0 || len(data) > SupportMaxImageBytes {
		return nil, ErrSupportInvalid
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || (format != "png" && format != "jpeg" && format != "webp") || cfg.Width < 1 || cfg.Height < 1 || cfg.Width > 8192 || cfg.Height > 8192 || int64(cfg.Width)*int64(cfg.Height) > 12000000 {
		return nil, ErrSupportInvalid
	}
	// Validate the full image, including truncated payloads. Pixel and upload-slot
	// limits bound decoder memory; neither filenames nor MIME headers are trusted.
	if _, _, err = image.Decode(bytes.NewReader(data)); err != nil {
		return nil, ErrSupportInvalid
	}
	return &SupportImage{Data: data, ContentType: "image/" + format}, nil
}

const supportMessageColumns = `m.id,m.from_admin,m.text,m.has_image,COALESCE(CASE WHEN a.ready AND a.expires_at>NOW() THEN a.id::text END,'') AS image_id,m.created_at`

type supportScanner interface{ Scan(...any) error }

func scanSupportMessage(row supportScanner, includeSender bool) (SupportMessage, error) {
	var m SupportMessage
	fields := []any{&m.ID, &m.FromAdmin, &m.Text, &m.HasImage, &m.ImageID, &m.CreatedAt}
	var sender SupportAdminSender
	if includeSender {
		fields = append(fields, &sender.ID, &sender.Email)
	}
	err := row.Scan(fields...)
	if includeSender && m.FromAdmin && sender.ID > 0 {
		m.AdminSender = &sender
	}
	return m, err
}

// The route determines the viewer. Customer queries never select sender identities.
func (s *SupportService) Messages(ctx context.Context, owner, before, after int64, admin bool) (SupportPage, error) {
	order := "DESC"
	if after > 0 {
		order = "ASC"
	}
	columns, senderJoin := supportMessageColumns, ""
	if admin {
		columns += `,COALESCE(m.sender_id,0),COALESCE(sender.email,'')`
		senderJoin = ` LEFT JOIN users sender ON m.from_admin AND sender.id=m.sender_id AND sender.deleted_at IS NULL`
	}
	rows, err := s.db.QueryContext(ctx, `SELECT `+columns+` FROM support_messages m LEFT JOIN support_images a ON a.id=m.image_id`+senderJoin+` WHERE m.user_id=$1 AND ($2::bigint=0 OR m.id<$2) AND ($3::bigint=0 OR m.id>$3) ORDER BY m.id `+order+` LIMIT 51`, owner, before, after)
	page := SupportPage{Items: []SupportMessage{}}
	if err != nil {
		return page, err
	}
	defer rows.Close()
	for rows.Next() {
		m, e := scanSupportMessage(rows, admin)
		if e != nil {
			return page, e
		}
		page.Items = append(page.Items, m)
	}
	if err = rows.Err(); err != nil {
		return page, err
	}
	page.HasMore = len(page.Items) > SupportPageSize
	if page.HasMore {
		page.Items = page.Items[:SupportPageSize]
	}
	if after == 0 {
		for i, j := 0, len(page.Items)-1; i < j; i, j = i+1, j-1 {
			page.Items[i], page.Items[j] = page.Items[j], page.Items[i]
		}
	}
	return page, nil
}

func (s *SupportService) Inbox(ctx context.Context, offset int) (SupportInbox, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT c.user_id,u.email,c.last_message_id,c.last_message_at,LEFT(m.text,100),m.has_image,(SELECT COUNT(*) FROM support_messages n WHERE n.user_id=c.user_id AND NOT n.from_admin AND n.id>c.admin_read_id) FROM support_conversations c JOIN users u ON u.id=c.user_id JOIN support_messages m ON m.id=c.last_message_id WHERE u.deleted_at IS NULL ORDER BY c.last_message_at DESC,c.user_id DESC LIMIT 51 OFFSET $1`, offset)
	p := SupportInbox{Items: []SupportConversation{}}
	if err != nil {
		return p, err
	}
	defer rows.Close()
	for rows.Next() {
		var c SupportConversation
		if err = rows.Scan(&c.UserID, &c.Email, &c.LastMessageID, &c.LastMessageAt, &c.Preview, &c.HasImage, &c.Unread); err != nil {
			return p, err
		}
		p.Items = append(p.Items, c)
	}
	if err = rows.Err(); err != nil {
		return p, err
	}
	p.HasMore = len(p.Items) > SupportPageSize
	if p.HasMore {
		p.Items = p.Items[:SupportPageSize]
	}
	return p, nil
}

// Visible customer tabs piggyback a heartbeat on an existing unread poll.
func (s *SupportService) TouchPresence(ctx context.Context, owner int64) {
	if s.presence == nil || owner <= 0 {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
	defer cancel()
	_ = s.presence.Touch(ctx, owner)
}

// CustomerOnline is only called for the conversation opened by an administrator.
func (s *SupportService) CustomerOnline(ctx context.Context, owner int64) (*bool, error) {
	var exists bool
	if err := s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM support_conversations c JOIN users u ON u.id=c.user_id WHERE c.user_id=$1 AND u.deleted_at IS NULL)`, owner).Scan(&exists); err != nil {
		return nil, err
	}
	if !exists {
		return nil, ErrSupportNotFound
	}
	if s.presence == nil {
		return nil, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
	defer cancel()
	online, err := s.presence.Online(ctx, owner)
	if err != nil {
		return nil, nil // A failed lookup means unknown, not offline.
	}
	return &online, nil
}

func (s *SupportService) Unread(ctx context.Context, owner int64, admin bool) (SupportUnread, error) {
	var n SupportUnread
	query := `SELECT COUNT(*),COALESCE(MAX(m.id),0) FROM support_messages m JOIN support_conversations c ON c.user_id=m.user_id WHERE m.user_id=$1 AND m.from_admin AND m.id>c.user_read_id`
	args := []any{owner}
	if admin {
		query = `SELECT COUNT(*),COALESCE(MAX(m.id),0) FROM support_messages m JOIN support_conversations c ON c.user_id=m.user_id JOIN users u ON u.id=c.user_id WHERE NOT m.from_admin AND m.id>c.admin_read_id AND u.deleted_at IS NULL`
		args = nil
	}
	err := s.db.QueryRowContext(ctx, query, args...).Scan(&n.Count, &n.LatestID)
	return n, err
}
func (s *SupportService) MarkRead(ctx context.Context, owner, through int64, admin bool) error {
	column := "user_read_id"
	if admin {
		column = "admin_read_id"
	}
	// Acknowledgement is capped at an actually displayed message belonging to this
	// conversation. Future messages cannot be swallowed by a forged high cursor.
	_, err := s.db.ExecContext(ctx, `UPDATE support_conversations SET `+column+`=GREATEST(`+column+`,$2) WHERE user_id=$1 AND EXISTS(SELECT 1 FROM support_messages WHERE user_id=$1 AND id=$2)`, owner, through)
	return err
}

func supportLock(ctx context.Context, tx *sql.Tx, owner int64) error {
	// bigint hash avoids the int32 user-ID limit of two-argument advisory locks.
	_, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1, $2))`, fmt.Sprintf("support:%d", owner), supportConversationLock)
	return err
}
func (s *SupportService) diskAvailable(ctx context.Context, pending, incoming int64) error {
	if err := os.MkdirAll(s.dir, 0700); err != nil {
		return fmt.Errorf("support directory: %w", err)
	}
	u, err := s.diskUsage(ctx, s.dir)
	if err != nil {
		return fmt.Errorf("support disk check: %w", err)
	}
	if u == nil || u.Total == 0 || u.Used+u.Free == 0 || u.Free < uint64(pending+incoming) {
		return ErrSupportFull
	}
	// Count reservations not yet reflected in filesystem usage, including those
	// from other instances. There is no fixed global quota or free-space floor.
	// Like gopsutil's Unix UsedPercent, exclude filesystem-reserved blocks from
	// usable capacity. Dividing by Total could understate Linux disk usage.
	if (float64(u.Used)+float64(pending+incoming))/float64(u.Used+u.Free)*100 > SupportMaxDiskPercent {
		return ErrSupportFull
	}
	return nil
}

func (s *SupportService) Send(ctx context.Context, owner, sender int64, admin bool, requestID, text string, img *SupportImage) (SupportMessage, error) {
	text = strings.TrimSpace(text)
	if owner <= 0 || sender <= 0 || (!admin && owner != sender) {
		return SupportMessage{}, ErrSupportNotFound
	}
	parsedID, err := uuid.Parse(requestID)
	if err != nil {
		return SupportMessage{}, ErrSupportInvalid
	}
	requestID = parsedID.String()
	if !utf8.ValidString(text) || strings.ContainsRune(text, '\x00') || utf8.RuneCountInString(text) > 4000 || (text == "" && img == nil) {
		return SupportMessage{}, ErrSupportInvalid
	}
	if img != nil && (len(img.Data) == 0 || len(img.Data) > SupportMaxImageBytes || (img.ContentType != "image/png" && img.ContentType != "image/jpeg" && img.ContentType != "image/webp")) {
		return SupportMessage{}, ErrSupportInvalid
	}
	hash := sha256.New()
	fmt.Fprintf(hash, "%d:%t:%s\x00", sender, admin, text)
	if img != nil {
		hash.Write(img.Data)
	}
	fingerprint := fmt.Sprintf("%x", hash.Sum(nil))
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return SupportMessage{}, err
	}
	defer tx.Rollback()
	if err = supportLock(ctx, tx, owner); err != nil {
		return SupportMessage{}, err
	}
	var existingID int64
	var existingFingerprint string
	err = tx.QueryRowContext(ctx, `SELECT id,fingerprint FROM support_messages WHERE user_id=$1 AND request_id=$2`, owner, requestID).Scan(&existingID, &existingFingerprint)
	if err == nil {
		if fingerprint != existingFingerprint {
			return SupportMessage{}, ErrSupportConflict
		}
		return scanSupportMessage(tx.QueryRowContext(ctx, `SELECT `+supportMessageColumns+` FROM support_messages m LEFT JOIN support_images a ON a.id=m.image_id WHERE m.id=$1`, existingID), false)
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return SupportMessage{}, err
	}
	// Do not create conversations for nonexistent or soft-deleted users.
	var valid bool
	if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM users WHERE id=$1 AND deleted_at IS NULL)`, owner).Scan(&valid); err != nil {
		return SupportMessage{}, err
	}
	if !valid {
		return SupportMessage{}, ErrSupportNotFound
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO support_conversations(user_id) VALUES($1) ON CONFLICT DO NOTHING`, owner); err != nil {
		return SupportMessage{}, err
	}
	if img == nil {
		m, e := s.insertMessage(ctx, tx, owner, sender, admin, requestID, fingerprint, text, false)
		if e != nil {
			return m, e
		}
		return m, tx.Commit()
	}
	if _, err = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock($1)`, supportQuotaLock); err != nil {
		return SupportMessage{}, err
	}
	var reservedOwner int64
	var reservedFingerprint string
	err = tx.QueryRowContext(ctx, `SELECT user_id,fingerprint FROM support_images WHERE id=$1`, requestID).Scan(&reservedOwner, &reservedFingerprint)
	pending := err == nil
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return SupportMessage{}, err
	}
	if pending && (reservedOwner != owner || reservedFingerprint != fingerprint) {
		return SupportMessage{}, ErrSupportConflict
	}
	var used, pendingBytes int64
	if err = tx.QueryRowContext(ctx, `SELECT COALESCE(SUM(byte_size) FILTER(WHERE user_id=$1),0) AS used,COALESCE(SUM(byte_size) FILTER(WHERE NOT ready),0) AS pending FROM support_images`, owner).Scan(&used, &pendingBytes); err != nil {
		return SupportMessage{}, err
	}
	incoming := int64(len(img.Data))
	if pending {
		incoming = 0 // This exact request already owns its durable reservation.
	}
	if used+incoming > SupportUserImageBytes {
		return SupportMessage{}, ErrSupportFull
	}
	if err = s.diskAvailable(ctx, pendingBytes, incoming); err != nil {
		return SupportMessage{}, err
	}
	if pending {
		if err = tx.Rollback(); err != nil {
			return SupportMessage{}, err
		}
		return s.finishImage(ctx, owner, sender, admin, requestID, fingerprint, text, img)
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO support_images(id,user_id,byte_size,content_type,fingerprint) VALUES($1,$2,$3,$4,$5)`, requestID, owner, len(img.Data), img.ContentType, fingerprint); err != nil {
		return SupportMessage{}, err
	}
	// This durable reservation also accounts for failed writes and process crashes.
	if err = tx.Commit(); err != nil {
		return SupportMessage{}, err
	}
	return s.finishImage(ctx, owner, sender, admin, requestID, fingerprint, text, img)
}

func (s *SupportService) insertMessage(ctx context.Context, tx *sql.Tx, owner, sender int64, admin bool, requestID, fingerprint, text string, hasImage bool) (SupportMessage, error) {
	var imageID any
	if hasImage {
		imageID = requestID
	}
	m := SupportMessage{FromAdmin: admin, Text: text, HasImage: hasImage}
	if hasImage {
		m.ImageID = requestID
	}
	err := tx.QueryRowContext(ctx, `INSERT INTO support_messages(user_id,sender_id,from_admin,request_id,fingerprint,text,has_image,image_id,created_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8,clock_timestamp()) RETURNING id,created_at`, owner, sender, admin, requestID, fingerprint, text, hasImage, imageID).Scan(&m.ID, &m.CreatedAt)
	if err != nil {
		return m, err
	}
	_, err = tx.ExecContext(ctx, `UPDATE support_conversations SET last_message_id=$2,last_message_at=$3 WHERE user_id=$1`, owner, m.ID, m.CreatedAt)
	return m, err
}
func (s *SupportService) finishImage(ctx context.Context, owner, sender int64, admin bool, requestID, fingerprint, text string, img *SupportImage) (SupportMessage, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return SupportMessage{}, err
	}
	defer tx.Rollback()
	if err = supportLock(ctx, tx, owner); err != nil {
		return SupportMessage{}, err
	}
	// Another identical request may have finished between reservation and this
	// transaction. Return it before opening the file or inserting a second row.
	var existingID int64
	var existingFingerprint string
	err = tx.QueryRowContext(ctx, `SELECT id,fingerprint FROM support_messages WHERE user_id=$1 AND request_id=$2`, owner, requestID).Scan(&existingID, &existingFingerprint)
	if err == nil {
		if existingFingerprint != fingerprint {
			return SupportMessage{}, ErrSupportConflict
		}
		return scanSupportMessage(tx.QueryRowContext(ctx, `SELECT `+supportMessageColumns+` FROM support_messages m LEFT JOIN support_images a ON a.id=m.image_id WHERE m.id=$1`, existingID), false)
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return SupportMessage{}, err
	}
	var id string
	// Keep cleanup away from an active file write and the following commit.
	if err = tx.QueryRowContext(ctx, `SELECT id FROM support_images WHERE id=$1 AND user_id=$2 AND fingerprint=$3 AND NOT ready AND expires_at>NOW() FOR UPDATE`, requestID, owner, fingerprint).Scan(&id); err != nil {
		return SupportMessage{}, err
	}
	// A failed/partial write can be retried under the same reservation. The stored
	// fingerprint binds all writers to identical bytes. Do not truncate: even if
	// cancellation releases a DB lock during a write, identical writes are safe.
	f, err := os.OpenFile(filepath.Join(s.dir, id), os.O_WRONLY|os.O_CREATE, 0600)
	if err != nil {
		return SupportMessage{}, err
	}
	_, writeErr := f.Write(img.Data)
	if writeErr == nil {
		writeErr = f.Sync()
	}
	closeErr := f.Close()
	if writeErr != nil {
		return SupportMessage{}, writeErr
	}
	if closeErr != nil {
		return SupportMessage{}, closeErr
	}
	m, err := s.insertMessage(ctx, tx, owner, sender, admin, requestID, fingerprint, text, true)
	if err != nil {
		return m, err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE support_images SET ready=TRUE,expires_at=NOW()+INTERVAL '30 days' WHERE id=$1`, requestID); err != nil {
		return m, err
	}
	// On uncertain commits retain both reservation and file; never delete a file
	// which may belong to a committed message. The janitor retries failed cleanup.
	return m, tx.Commit()
}

func (s *SupportService) Image(ctx context.Context, owner int64, admin bool, id string) ([]byte, string, error) {
	parsedID, err := uuid.Parse(id)
	if err != nil {
		return nil, "", ErrSupportNotFound
	}
	id = parsedID.String()
	var contentType string
	err = s.db.QueryRowContext(ctx, `SELECT a.content_type FROM support_images a JOIN support_messages m ON m.image_id=a.id JOIN users u ON u.id=m.user_id WHERE a.id=$1 AND a.ready AND a.expires_at>NOW() AND u.deleted_at IS NULL AND ($2::boolean OR m.user_id=$3)`, id, admin, owner).Scan(&contentType)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, "", ErrSupportNotFound
	}
	if err != nil {
		return nil, "", err
	}
	data, err := os.ReadFile(filepath.Join(s.dir, id))
	if errors.Is(err, os.ErrNotExist) {
		return nil, "", ErrSupportNotFound
	}
	return data, contentType, err
}

// Physical removal precedes quota release. A failed removal or commit leaves
// the row charged, so repeated failed deletions cannot bypass storage accounting.
const supportExpiredCondition = `(a.expires_at<=NOW() OR (a.ready AND NOT EXISTS(SELECT 1 FROM support_messages m JOIN users u ON u.id=m.user_id WHERE m.image_id=a.id AND u.deleted_at IS NULL)))`

func (s *SupportService) Cleanup(ctx context.Context) error {
	rows, err := s.db.QueryContext(ctx, `SELECT a.id FROM support_images a WHERE `+supportExpiredCondition+` ORDER BY a.expires_at LIMIT 500`)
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
	var failures []error
	for _, id := range ids {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		// One inaccessible file must not prevent the rest of the batch expiring.
		if err = s.cleanupImage(ctx, id); err != nil {
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}
func (s *SupportService) cleanupImage(ctx context.Context, id string) error {
	parsed, err := uuid.Parse(id)
	if err != nil {
		return err
	}
	id = parsed.String()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var locked string
	err = tx.QueryRowContext(ctx, `SELECT a.id FROM support_images a WHERE a.id=$1 AND `+supportExpiredCondition+` FOR UPDATE OF a SKIP LOCKED`, id).Scan(&locked)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	err = os.Remove(filepath.Join(s.dir, id))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM support_images WHERE id=$1`, id); err != nil {
		return err
	}
	return tx.Commit()
}
