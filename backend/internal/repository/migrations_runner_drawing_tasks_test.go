package repository

import (
	"context"
	"database/sql"
	"regexp"
	"testing"
	"testing/fstest"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/Wei-Shaw/sub2api/migrations"
	"github.com/stretchr/testify/require"
)

func TestDrawingTaskIndexMigrationRecoversInterruptedBuild(t *testing.T) {
	const name = "258_drawing_tasks_index_notx.sql"
	const index = "drawing_messages_user_seq_idx"
	content, err := migrations.FS.ReadFile(name)
	require.NoError(t, err)
	for _, invalid := range []bool{false, true} {
		t.Run(map[bool]string{false: "preserves_valid_index", true: "rebuilds_invalid_index"}[invalid], func(t *testing.T) {
			db, mock, err := sqlmock.New()
			require.NoError(t, err)
			defer db.Close()
			prepareMigrationsBootstrapExpectations(mock)
			mock.ExpectQuery(regexp.QuoteMeta("SELECT checksum FROM schema_migrations WHERE filename = $1")).
				WithArgs(name).WillReturnError(sql.ErrNoRows)
			mock.ExpectQuery(`SELECT EXISTS \(`).WithArgs(index).
				WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(invalid))
			if invalid {
				mock.ExpectExec("DROP INDEX CONCURRENTLY IF EXISTS " + index).WillReturnResult(sqlmock.NewResult(0, 0))
			}
			mock.ExpectExec("CREATE INDEX CONCURRENTLY IF NOT EXISTS " + index).WillReturnResult(sqlmock.NewResult(0, 0))
			mock.ExpectExec(regexp.QuoteMeta("INSERT INTO schema_migrations (filename, checksum) VALUES ($1, $2)")).
				WithArgs(name, sqlmock.AnyArg()).WillReturnResult(sqlmock.NewResult(1, 1))
			mock.ExpectExec(regexp.QuoteMeta("SELECT pg_advisory_unlock($1)")).
				WithArgs(migrationsAdvisoryLockID).WillReturnResult(sqlmock.NewResult(0, 1))
			err = applyMigrationsFS(context.Background(), db, fstest.MapFS{name: &fstest.MapFile{Data: content}})
			require.NoError(t, err)
			require.NoError(t, mock.ExpectationsWereMet())
		})
	}
}
