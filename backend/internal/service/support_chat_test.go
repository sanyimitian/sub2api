package service

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/google/uuid"
	"github.com/shirou/gopsutil/v4/disk"
	"github.com/stretchr/testify/require"
)

func supportTestService(t *testing.T) (*SupportService, sqlmock.Sqlmock) {
	t.Helper()
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, mock.ExpectationsWereMet()); db.Close() })
	return &SupportService{db: db, dir: t.TempDir(), diskUsage: func(context.Context, string) (*disk.UsageStat, error) {
		return &disk.UsageStat{Total: 20 << 30, Used: 10 << 30, Free: 10 << 30, UsedPercent: 50}, nil
	}}, mock
}

type supportPresenceStub struct {
	touched []int64
	checked []int64
	err     error
}

func (p *supportPresenceStub) Touch(_ context.Context, id int64) error {
	p.touched = append(p.touched, id)
	return p.err
}

func (p *supportPresenceStub) Online(_ context.Context, id int64) (bool, error) {
	p.checked = append(p.checked, id)
	return id == 7, p.err
}

func TestSupportRegularPollingDoesNotAccessPresence(t *testing.T) {
	s, mock := supportTestService(t)
	presence := &supportPresenceStub{}
	s.presence = presence
	for _, admin := range []bool{true, false} {
		mock.ExpectQuery("SELECT COUNT").WillReturnRows(sqlmock.NewRows([]string{"count", "latest"}).AddRow(1, 12))
		n, err := s.Unread(context.Background(), 7, admin)
		require.NoError(t, err)
		require.Equal(t, SupportUnread{Count: 1, LatestID: 12}, n)
	}
	rows := sqlmock.NewRows([]string{"user_id", "email", "id", "sent", "preview", "image", "unread"}).
		AddRow(7, "customer@example.com", 12, time.Now(), "hi", false, 2)
	mock.ExpectQuery("SELECT c.user_id").WithArgs(0).WillReturnRows(rows)
	page, err := s.Inbox(context.Background(), 0)
	require.NoError(t, err)
	require.Len(t, page.Items, 1)
	require.Empty(t, presence.checked)
	require.Empty(t, presence.touched)
}

func TestSupportPresenceOnlyForExistingConversation(t *testing.T) {
	s, mock := supportTestService(t)
	presence := &supportPresenceStub{}
	s.presence = presence
	ctx := context.Background()
	check := func(id int64, exists bool) (*bool, error) {
		mock.ExpectQuery("SELECT EXISTS.*support_conversations.*u.deleted_at IS NULL").WithArgs(id).
			WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(exists))
		return s.CustomerOnline(ctx, id)
	}
	_, err := check(9, false)
	require.ErrorIs(t, err, ErrSupportNotFound)
	require.Empty(t, presence.checked)
	for _, id := range []int64{7, 8} {
		online, err := check(id, true)
		require.NoError(t, err)
		require.NotNil(t, online)
		require.Equal(t, id == 7, *online)
	}
	require.Equal(t, []int64{7, 8}, presence.checked)
	require.Empty(t, presence.touched)

	presence.err = errors.New("cache down")
	online, err := check(7, true)
	require.NoError(t, err)
	require.Nil(t, online)
	s.TouchPresence(ctx, 7)
	require.Equal(t, []int64{7}, presence.touched)
}

func supportTestPNG(t *testing.T) []byte {
	t.Helper()
	var b bytes.Buffer
	require.NoError(t, png.Encode(&b, image.NewNRGBA(image.Rect(0, 0, 2, 2))))
	return b.Bytes()
}
func supportExpectStart(mock sqlmock.Sqlmock, id string) {
	mock.ExpectBegin()
	mock.ExpectExec("SELECT pg_advisory_xact_lock").WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectQuery("SELECT id,fingerprint").WithArgs(int64(7), id).WillReturnError(sql.ErrNoRows)
	mock.ExpectQuery("SELECT EXISTS.*users").WithArgs(int64(7)).WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(true))
	mock.ExpectExec("INSERT INTO support_conversations").WithArgs(int64(7)).WillReturnResult(sqlmock.NewResult(0, 1))
}
func supportExpectQuota(mock sqlmock.Sqlmock, id string, used int64) {
	mock.ExpectExec("SELECT pg_advisory_xact_lock").WithArgs(supportQuotaLock).WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectQuery("SELECT user_id,fingerprint FROM support_images").WithArgs(id).WillReturnError(sql.ErrNoRows)
	mock.ExpectQuery("SELECT COALESCE.*SUM").WithArgs(int64(7)).WillReturnRows(sqlmock.NewRows([]string{"used", "pending"}).AddRow(used, 0))
}
func TestSupportImageValidation(t *testing.T) {
	valid := supportTestPNG(t)
	img, err := ParseSupportImage(valid)
	require.NoError(t, err)
	require.Equal(t, "image/png", img.ContentType)
	for name, data := range map[string][]byte{"empty": nil, "svg": []byte(`<svg onload="alert(1)"></svg>`), "fake jpeg": []byte("not an image"), "truncated": valid[:len(valid)/2], "oversize": make([]byte, SupportMaxImageBytes+1)} {
		t.Run(name, func(t *testing.T) { _, err := ParseSupportImage(data); require.ErrorIs(t, err, ErrSupportInvalid) })
	}
	var b bytes.Buffer
	require.NoError(t, png.Encode(&b, image.NewNRGBA(image.Rect(0, 0, 8193, 1))))
	_, err = ParseSupportImage(b.Bytes())
	require.ErrorIs(t, err, ErrSupportInvalid)
	// Exactly 5 MiB is accepted; the server decides from actual bytes, not MIME.
	_, err = ParseSupportImage(append(valid, make([]byte, SupportMaxImageBytes-len(valid))...))
	require.NoError(t, err)
}
func TestSupportRejectsInvalidSendBeforeDatabase(t *testing.T) {
	s := &SupportService{}
	for _, tc := range []struct {
		owner, sender int64
		text, id      string
	}{{8, 7, "hello", uuid.NewString()}, {7, 7, "", uuid.NewString()}, {7, 7, "hello", "../../image"}, {7, 7, string(bytes.Repeat([]byte("x"), 4001)), uuid.NewString()}, {7, 7, string([]byte{0xff}), uuid.NewString()}} {
		_, err := s.Send(context.Background(), tc.owner, tc.sender, false, tc.id, tc.text, nil)
		require.Error(t, err)
	}
}
func TestSupportQuotaAndDiskFailClosed(t *testing.T) {
	for _, name := range []string{"user full", "disk low", "disk percent", "disk unavailable", "disk unknown size"} {
		t.Run(name, func(t *testing.T) {
			s, mock := supportTestService(t)
			id := uuid.NewString()
			supportExpectStart(mock, id)
			var used int64
			if name == "user full" {
				used = SupportUserImageBytes
			}
			supportExpectQuota(mock, id, used)
			s.diskUsage = func(context.Context, string) (*disk.UsageStat, error) {
				if name == "disk unavailable" {
					return nil, errors.New("unavailable")
				}
				if name == "disk percent" {
					return &disk.UsageStat{Total: 100 << 30, Used: 94 << 30, Free: 6 << 30, UsedPercent: 94}, nil
				}
				if name == "disk unknown size" {
					return &disk.UsageStat{Free: 10 << 30}, nil
				}
				return &disk.UsageStat{Total: 100 << 30, Free: 1}, nil
			}
			mock.ExpectRollback()
			_, err := s.Send(context.Background(), 7, 7, false, id, "", &SupportImage{Data: supportTestPNG(t), ContentType: "image/png"})
			require.Error(t, err)
			files, e := os.ReadDir(s.dir)
			require.NoError(t, e)
			require.Empty(t, files)
		})
	}
}
func TestSupportTextDoesNotDependOnImageCapacity(t *testing.T) {
	s, mock := supportTestService(t)
	id := uuid.NewString()
	supportExpectStart(mock, id)
	s.diskUsage = func(context.Context, string) (*disk.UsageStat, error) {
		t.Fatal("text must not check image disk capacity")
		return nil, nil
	}
	mock.ExpectQuery("INSERT INTO support_messages").WithArgs(int64(7), int64(7), false, id, sqlmock.AnyArg(), "hello", false, nil).WillReturnRows(sqlmock.NewRows([]string{"id", "created_at"}).AddRow(15, time.Now()))
	mock.ExpectExec("UPDATE support_conversations").WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()
	m, err := s.Send(context.Background(), 7, 7, false, id, " hello ", nil)
	require.NoError(t, err)
	require.Equal(t, "hello", m.Text)
	require.False(t, m.HasImage)
}
func TestSupportImageReservationPrecedesFileAndSurvivesUncertainCommit(t *testing.T) {
	for _, failCommit := range []bool{false, true} {
		t.Run(map[bool]string{false: "success", true: "uncertain commit"}[failCommit], func(t *testing.T) {
			s, mock := supportTestService(t)
			id := uuid.NewString()
			img := &SupportImage{Data: supportTestPNG(t), ContentType: "image/png"}
			supportExpectStart(mock, id)
			// An image may fill the user's final bytes up to exactly 100 MiB.
			require.Equal(t, 100<<20, SupportUserImageBytes)
			supportExpectQuota(mock, id, SupportUserImageBytes-int64(len(img.Data)))
			mock.ExpectExec("INSERT INTO support_images").WithArgs(id, int64(7), len(img.Data), "image/png", sqlmock.AnyArg()).WillReturnResult(sqlmock.NewResult(0, 1))
			mock.ExpectCommit()
			mock.ExpectBegin()
			mock.ExpectExec("SELECT pg_advisory_xact_lock").WillReturnResult(sqlmock.NewResult(0, 1))
			mock.ExpectQuery("SELECT id,fingerprint").WithArgs(int64(7), id).WillReturnError(sql.ErrNoRows)
			mock.ExpectQuery("SELECT id FROM support_images.*FOR UPDATE").WithArgs(id, int64(7), sqlmock.AnyArg()).WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(id))
			mock.ExpectQuery("INSERT INTO support_messages").WillReturnRows(sqlmock.NewRows([]string{"id", "created_at"}).AddRow(16, time.Now()))
			mock.ExpectExec("UPDATE support_conversations").WillReturnResult(sqlmock.NewResult(0, 1))
			mock.ExpectExec("UPDATE support_images SET ready=TRUE").WithArgs(id).WillReturnResult(sqlmock.NewResult(0, 1))
			commit := mock.ExpectCommit()
			if failCommit {
				commit.WillReturnError(errors.New("connection lost after commit"))
			}
			m, err := s.Send(context.Background(), 7, 7, false, id, "screenshot", img)
			if failCommit {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
				require.Equal(t, id, m.ImageID)
			}
			data, e := os.ReadFile(filepath.Join(s.dir, id))
			require.NoError(t, e)
			require.Equal(t, img.Data, data)
		})
	}
}
func TestSupportReservationCommitFailureNeverWritesFile(t *testing.T) {
	s, mock := supportTestService(t)
	id := uuid.NewString()
	supportExpectStart(mock, id)
	supportExpectQuota(mock, id, 0)
	mock.ExpectExec("INSERT INTO support_images").WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit().WillReturnError(errors.New("commit failed"))
	_, err := s.Send(context.Background(), 7, 7, false, id, "", &SupportImage{Data: supportTestPNG(t), ContentType: "image/png"})
	require.Error(t, err)
	files, e := os.ReadDir(s.dir)
	require.NoError(t, e)
	require.Empty(t, files)
}
func TestSupportImageRetryResumesReservationAndPartialFile(t *testing.T) {
	for _, initial := range []string{"missing", "partial", "complete"} {
		t.Run(initial, func(t *testing.T) {
			s, mock := supportTestService(t)
			id := uuid.NewString()
			data := supportTestPNG(t)
			fingerprint := fmt.Sprintf("%x", sha256.Sum256(append([]byte("7:false:caption\x00"), data...)))
			if initial != "missing" {
				previous := data
				if initial == "partial" {
					previous = data[:len(data)/2]
				}
				require.NoError(t, os.WriteFile(filepath.Join(s.dir, id), previous, 0600))
			}
			supportExpectStart(mock, id)
			mock.ExpectExec("SELECT pg_advisory_xact_lock").WithArgs(supportQuotaLock).WillReturnResult(sqlmock.NewResult(0, 1))
			mock.ExpectQuery("SELECT user_id,fingerprint FROM support_images").WithArgs(id).WillReturnRows(sqlmock.NewRows([]string{"user_id", "fingerprint"}).AddRow(7, fingerprint))
			// Retrying must succeed even when the existing reservation fills the quota.
			mock.ExpectQuery("SELECT COALESCE.*SUM").WillReturnRows(sqlmock.NewRows([]string{"used", "pending"}).AddRow(SupportUserImageBytes, len(data)))
			mock.ExpectRollback()
			mock.ExpectBegin()
			mock.ExpectExec("SELECT pg_advisory_xact_lock").WillReturnResult(sqlmock.NewResult(0, 1))
			mock.ExpectQuery("SELECT id,fingerprint").WithArgs(int64(7), id).WillReturnError(sql.ErrNoRows)
			mock.ExpectQuery("SELECT id FROM support_images.*fingerprint.*FOR UPDATE").WithArgs(id, int64(7), fingerprint).WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(id))
			mock.ExpectQuery("INSERT INTO support_messages").WillReturnRows(sqlmock.NewRows([]string{"id", "created_at"}).AddRow(16, time.Now()))
			mock.ExpectExec("UPDATE support_conversations").WillReturnResult(sqlmock.NewResult(0, 1))
			mock.ExpectExec("UPDATE support_images SET ready=TRUE").WithArgs(id).WillReturnResult(sqlmock.NewResult(0, 1))
			mock.ExpectCommit()
			m, err := s.Send(context.Background(), 7, 7, false, id, "caption", &SupportImage{Data: data, ContentType: "image/png"})
			require.NoError(t, err)
			require.Equal(t, id, m.ImageID)
			actual, err := os.ReadFile(filepath.Join(s.dir, id))
			require.NoError(t, err)
			require.Equal(t, data, actual)
		})
	}
}
func TestSupportPendingUploadCannotBeReusedWithAnotherPayloadOrOwner(t *testing.T) {
	for _, owner := range []int64{7, 8} {
		t.Run(fmt.Sprint(owner), func(t *testing.T) {
			s, mock := supportTestService(t)
			id := uuid.NewString()
			supportExpectStart(mock, id)
			mock.ExpectExec("SELECT pg_advisory_xact_lock").WillReturnResult(sqlmock.NewResult(0, 1))
			mock.ExpectQuery("SELECT user_id,fingerprint").WillReturnRows(sqlmock.NewRows([]string{"user_id", "fingerprint"}).AddRow(owner, "other-payload"))
			mock.ExpectRollback()
			_, err := s.Send(context.Background(), 7, 7, false, id, "caption", &SupportImage{Data: supportTestPNG(t), ContentType: "image/png"})
			require.ErrorIs(t, err, ErrSupportConflict)
			files, err := os.ReadDir(s.dir)
			require.NoError(t, err)
			require.Empty(t, files)
		})
	}
}
func TestSupportConcurrentImageFinishReturnsCommittedMessage(t *testing.T) {
	s, mock := supportTestService(t)
	id := uuid.NewString()
	mock.ExpectBegin()
	mock.ExpectExec("SELECT pg_advisory_xact_lock").WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectQuery("SELECT id,fingerprint").WithArgs(int64(7), id).WillReturnRows(sqlmock.NewRows([]string{"id", "fingerprint"}).AddRow(15, "matching"))
	mock.ExpectQuery("SELECT m.id").WithArgs(int64(15)).WillReturnRows(sqlmock.NewRows([]string{"id", "from_admin", "text", "has_image", "image_id", "created_at"}).AddRow(15, false, "caption", true, id, time.Now()))
	mock.ExpectRollback()
	m, err := s.finishImage(context.Background(), 7, 7, false, id, "matching", "caption", nil)
	require.NoError(t, err)
	require.Equal(t, int64(15), m.ID)
	files, err := os.ReadDir(s.dir)
	require.NoError(t, err)
	require.Empty(t, files) // The duplicate must not open or rewrite the image.
}
func TestSupportImageOwnershipAndExpiration(t *testing.T) {
	s, mock := supportTestService(t)
	id := uuid.NewString()
	mock.ExpectQuery("SELECT a.content_type.*a.expires_at>NOW.*m.user_id").WithArgs(id, false, int64(8)).WillReturnError(sql.ErrNoRows)
	_, _, err := s.Image(context.Background(), 8, false, id)
	require.ErrorIs(t, err, ErrSupportNotFound)
	_, _, err = s.Image(context.Background(), 7, false, "../../etc/passwd")
	require.ErrorIs(t, err, ErrSupportNotFound)
	require.NoError(t, os.WriteFile(filepath.Join(s.dir, id), []byte("private image"), 0600))
	mock.ExpectQuery("SELECT a.content_type").WithArgs(id, true, int64(1)).WillReturnRows(sqlmock.NewRows([]string{"content_type"}).AddRow("image/png"))
	data, mime, err := s.Image(context.Background(), 1, true, id)
	require.NoError(t, err)
	require.Equal(t, "image/png", mime)
	require.Equal(t, "private image", string(data))
}
func TestSupportCleanupFailureDoesNotReleaseQuotaOrBlockOthers(t *testing.T) {
	s, mock := supportTestService(t)
	bad, good := uuid.NewString(), uuid.NewString()
	require.NoError(t, os.Mkdir(filepath.Join(s.dir, bad), 0700))
	require.NoError(t, os.WriteFile(filepath.Join(s.dir, bad, "child"), []byte("locked"), 0600))
	require.NoError(t, os.WriteFile(filepath.Join(s.dir, good), []byte("old"), 0600))
	mock.ExpectQuery("SELECT a.id FROM support_images.*LIMIT 500").WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(bad).AddRow(good))
	mock.ExpectBegin()
	mock.ExpectQuery("SELECT a.id.*FOR UPDATE").WithArgs(bad).WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(bad))
	mock.ExpectRollback()
	mock.ExpectBegin()
	mock.ExpectQuery("SELECT a.id.*FOR UPDATE").WithArgs(good).WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(good))
	mock.ExpectExec("DELETE FROM support_images").WithArgs(good).WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()
	require.Error(t, s.Cleanup(context.Background()))
	_, err := os.Stat(filepath.Join(s.dir, good))
	require.True(t, os.IsNotExist(err))
	_, err = os.Stat(filepath.Join(s.dir, bad))
	require.NoError(t, err)
}
func TestSupportCleanupRetriesMissingFileAfterDatabaseFailure(t *testing.T) {
	s, mock := supportTestService(t)
	id := uuid.NewString()
	require.NoError(t, os.WriteFile(filepath.Join(s.dir, id), []byte("old"), 0600))
	for attempt := 0; attempt < 2; attempt++ {
		mock.ExpectBegin()
		mock.ExpectQuery("SELECT a.id.*FOR UPDATE").WithArgs(id).WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(id))
		remove := mock.ExpectExec("DELETE FROM support_images").WithArgs(id)
		if attempt == 0 {
			remove.WillReturnError(errors.New("database unavailable"))
			mock.ExpectRollback()
			require.Error(t, s.cleanupImage(context.Background(), id))
		} else {
			remove.WillReturnResult(sqlmock.NewResult(0, 1))
			mock.ExpectCommit()
			require.NoError(t, s.cleanupImage(context.Background(), id))
		}
	}
}
func TestSupportHistoryPaginationAndReadCursor(t *testing.T) {
	s, mock := supportTestService(t)
	rows := sqlmock.NewRows([]string{"id", "from_admin", "text", "has_image", "image_id", "created_at"})
	for i := 51; i >= 1; i-- {
		rows.AddRow(i, false, "hello", false, "", time.Now())
	}
	mock.ExpectQuery("SELECT m.id.*ORDER BY m.id DESC LIMIT 51").WithArgs(int64(7), int64(0), int64(0)).WillReturnRows(rows)
	p, err := s.Messages(context.Background(), 7, 0, 0, false)
	require.NoError(t, err)
	require.True(t, p.HasMore)
	require.Len(t, p.Items, 50)
	require.Equal(t, int64(2), p.Items[0].ID)
	require.Equal(t, int64(51), p.Items[49].ID)
	mock.ExpectExec("UPDATE support_conversations SET admin_read_id=GREATEST.*EXISTS.*user_id=\\$1 AND id=\\$2").WithArgs(int64(7), int64(51)).WillReturnResult(sqlmock.NewResult(0, 1))
	require.NoError(t, s.MarkRead(context.Background(), 7, 51, true))
}

func TestSupportRetryDoesNotCreateAnotherMessageOrImage(t *testing.T) {
	for _, conflict := range []bool{false, true} {
		t.Run(fmt.Sprint(conflict), func(t *testing.T) {
			s, mock := supportTestService(t)
			id := uuid.NewString()
			fingerprint := fmt.Sprintf("%x", sha256.Sum256([]byte("7:false:hello\x00")))
			if conflict {
				fingerprint = "another payload"
			}
			mock.ExpectBegin()
			mock.ExpectExec("SELECT pg_advisory_xact_lock").WillReturnResult(sqlmock.NewResult(0, 1))
			mock.ExpectQuery("SELECT id,fingerprint").WithArgs(int64(7), id).WillReturnRows(sqlmock.NewRows([]string{"id", "fingerprint"}).AddRow(15, fingerprint))
			if !conflict {
				mock.ExpectQuery("SELECT m.id").WithArgs(int64(15)).WillReturnRows(sqlmock.NewRows([]string{"id", "from_admin", "text", "has_image", "image_id", "created_at"}).AddRow(15, false, "hello", false, "", time.Now()))
			}
			mock.ExpectRollback()
			m, err := s.Send(context.Background(), 7, 7, false, id, "hello", nil)
			if conflict {
				require.ErrorIs(t, err, ErrSupportConflict)
			} else {
				require.NoError(t, err)
				require.Equal(t, int64(15), m.ID)
			}
		})
	}
}
func TestSupportDiskGuardAccountsForOtherPendingUploads(t *testing.T) {
	s, _ := supportTestService(t)
	s.diskUsage = func(context.Context, string) (*disk.UsageStat, error) {
		// 200 MiB is reserved by the filesystem and must not dilute usage.
		return &disk.UsageStat{Total: 1200 << 20, Used: 920 << 20, Free: 80 << 20, UsedPercent: 92}, nil
	}
	// No absolute 1 GiB free-space requirement: the percentage governs.
	require.NoError(t, s.diskAvailable(context.Background(), 0, SupportMaxImageBytes))
	// Exactly 93% after all reserved uploads is still permitted.
	require.NoError(t, s.diskAvailable(context.Background(), 5<<20, SupportMaxImageBytes))
	require.ErrorIs(t, s.diskAvailable(context.Background(), 10<<20, SupportMaxImageBytes), ErrSupportFull)
	s.diskUsage = func(context.Context, string) (*disk.UsageStat, error) {
		return &disk.UsageStat{Total: 1000 << 20, Used: 930 << 20, Free: 70 << 20, UsedPercent: 93}, nil
	}
	require.ErrorIs(t, s.diskAvailable(context.Background(), 0, SupportMaxImageBytes), ErrSupportFull)
}
