//go:build unit

package repository

import (
	"context"
	"database/sql"
	"testing"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/stretchr/testify/require"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	_ "modernc.org/sqlite"
)

func TestModelBenchmarkGroupIDsExcludeSoftDeletedGroups(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	require.NoError(t, err)
	db.SetMaxOpenConns(1)
	client := dbent.NewClient(dbent.Driver(entsql.OpenDB(dialect.SQLite, db)))
	t.Cleanup(func() { _ = client.Close() })
	_, err = db.Exec(`CREATE TABLE groups (id INTEGER PRIMARY KEY, name TEXT, status TEXT, deleted_at DATETIME);
		INSERT INTO groups VALUES (7, 'Premium', 'active', CURRENT_TIMESTAMP),
			(8, 'Premium', 'active', NULL), (9, 'Paused', 'inactive', NULL)`)
	require.NoError(t, err)

	repo := newGroupRepositoryWithSQL(client, db)
	ids, err := repo.ListExistingIDs(context.Background())
	require.NoError(t, err)
	require.ElementsMatch(t, []int64{8, 9}, ids)
}
