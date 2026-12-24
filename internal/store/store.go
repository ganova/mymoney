// Package store adalah lapisan data SQLite untuk MyMoney.
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	_ "modernc.org/sqlite"
)

// ErrNotFound dikembalikan bila baris tidak ditemukan.
var ErrNotFound = errors.New("data tidak ditemukan")

// ValidationError adalah kesalahan input yang aman ditampilkan ke pengguna.
type ValidationError struct{ Msg string }

func (e *ValidationError) Error() string { return e.Msg }

func invalid(format string, a ...any) error { return &ValidationError{Msg: fmt.Sprintf(format, a...)} }

// Store membungkus koneksi database.
type Store struct {
	DB  *sql.DB
	Loc *time.Location
	// Path file database (untuk fitur backup).
	Path string
}

// Open membuka (dan bila perlu membuat) database di dataDir.
func Open(dataDir string, loc *time.Location) (*Store, error) {
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return nil, err
	}
	path := filepath.Join(dataDir, "mymoney.db")
	dsn := "file:" + path + "?_pragma=foreign_keys(1)&_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=synchronous(NORMAL)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	// SQLite paling aman dengan satu penulis; baca tetap cepat lewat WAL.
	db.SetMaxOpenConns(1)
	s := &Store{DB: db, Loc: loc, Path: path}
	if err := s.migrate(context.Background()); err != nil {
		db.Close()
		return nil, fmt.Errorf("migrasi: %w", err)
	}
	return s, nil
}

// OpenMemory membuka database in-memory (untuk tes).
func OpenMemory(loc *time.Location) (*Store, error) {
	db, err := sql.Open("sqlite", "file::memory:?_pragma=foreign_keys(1)")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	s := &Store{DB: db, Loc: loc}
	if err := s.migrate(context.Background()); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *Store) Close() error { return s.DB.Close() }

// Today mengembalikan tanggal hari ini di zona waktu pengguna.
func (s *Store) Today() time.Time {
	n := time.Now().In(s.Loc)
	return time.Date(n.Year(), n.Month(), n.Day(), 0, 0, 0, 0, time.UTC)
}

var migrations = []string{
	// v1: skema awal
	`
CREATE TABLE settings (
  key   TEXT PRIMARY KEY,
  value TEXT NOT NULL
);

CREATE TABLE accounts (
  id              INTEGER PRIMARY KEY AUTOINCREMENT,
  name            TEXT NOT NULL,
  type            TEXT NOT NULL DEFAULT 'bank',
  icon            TEXT NOT NULL DEFAULT '',
  color           TEXT NOT NULL DEFAULT '',
  opening_balance INTEGER NOT NULL DEFAULT 0,
  aliases         TEXT NOT NULL DEFAULT '',
  archived        INTEGER NOT NULL DEFAULT 0,
  sort            INTEGER NOT NULL DEFAULT 0,
  created_at      TEXT NOT NULL DEFAULT (datetime('now'))
);

CREATE TABLE categories (
  id       INTEGER PRIMARY KEY AUTOINCREMENT,
  name     TEXT NOT NULL,
  kind     TEXT NOT NULL DEFAULT 'expense',
  grp      TEXT NOT NULL DEFAULT '',
  icon     TEXT NOT NULL DEFAULT '',
  color    TEXT NOT NULL DEFAULT '',
  keywords TEXT NOT NULL DEFAULT '',
  archived INTEGER NOT NULL DEFAULT 0,
  sort     INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE debts (
  id         INTEGER PRIMARY KEY AUTOINCREMENT,
  name       TEXT NOT NULL,
  total      INTEGER NOT NULL DEFAULT 0,
  monthly    INTEGER NOT NULL DEFAULT 0,
  due_day    INTEGER NOT NULL DEFAULT 0,
  note       TEXT NOT NULL DEFAULT '',
  archived   INTEGER NOT NULL DEFAULT 0,
  created_at TEXT NOT NULL DEFAULT (datetime('now'))
);

CREATE TABLE transactions (
  id            INTEGER PRIMARY KEY AUTOINCREMENT,
  date          TEXT NOT NULL,
  type          TEXT NOT NULL CHECK (type IN ('expense','income','transfer','adjust')),
  amount        INTEGER NOT NULL,
  account_id    INTEGER NOT NULL REFERENCES accounts(id),
  to_account_id INTEGER REFERENCES accounts(id),
  category_id   INTEGER REFERENCES categories(id) ON DELETE SET NULL,
  debt_id       INTEGER REFERENCES debts(id) ON DELETE SET NULL,
  description   TEXT NOT NULL DEFAULT '',
  note          TEXT NOT NULL DEFAULT '',
  source        TEXT NOT NULL DEFAULT 'manual',
  raw           TEXT NOT NULL DEFAULT '',
  created_at    TEXT NOT NULL DEFAULT (datetime('now')),
  updated_at    TEXT NOT NULL DEFAULT (datetime('now'))
);
CREATE INDEX idx_tx_date ON transactions(date);
CREATE INDEX idx_tx_account ON transactions(account_id, date);
CREATE INDEX idx_tx_to_account ON transactions(to_account_id);
CREATE INDEX idx_tx_category ON transactions(category_id, date);
CREATE INDEX idx_tx_debt ON transactions(debt_id);

CREATE TABLE budgets (
  id          INTEGER PRIMARY KEY AUTOINCREMENT,
  period      TEXT NOT NULL,
  category_id INTEGER NOT NULL REFERENCES categories(id) ON DELETE CASCADE,
  amount      INTEGER NOT NULL DEFAULT 0,
  due_day     INTEGER NOT NULL DEFAULT 0,
  account_id  INTEGER REFERENCES accounts(id) ON DELETE SET NULL,
  note        TEXT NOT NULL DEFAULT '',
  UNIQUE (period, category_id)
);

CREATE TABLE rules (
  id          INTEGER PRIMARY KEY AUTOINCREMENT,
  pattern     TEXT NOT NULL UNIQUE,
  type        TEXT NOT NULL DEFAULT '',
  category_id INTEGER REFERENCES categories(id) ON DELETE CASCADE,
  account_id  INTEGER REFERENCES accounts(id) ON DELETE SET NULL,
  hits        INTEGER NOT NULL DEFAULT 1,
  updated_at  TEXT NOT NULL DEFAULT (datetime('now'))
);

CREATE TABLE api_tokens (
  id           INTEGER PRIMARY KEY AUTOINCREMENT,
  name         TEXT NOT NULL,
  token_hash   TEXT NOT NULL UNIQUE,
  prefix       TEXT NOT NULL,
  created_at   TEXT NOT NULL DEFAULT (datetime('now')),
  last_used_at TEXT
);

CREATE TABLE ai_logs (
  id                 INTEGER PRIMARY KEY AUTOINCREMENT,
  kind               TEXT NOT NULL,
  model              TEXT NOT NULL,
  input_tokens       INTEGER NOT NULL DEFAULT 0,
  output_tokens      INTEGER NOT NULL DEFAULT 0,
  cache_read_tokens  INTEGER NOT NULL DEFAULT 0,
  cache_write_tokens INTEGER NOT NULL DEFAULT 0,
  duration_ms        INTEGER NOT NULL DEFAULT 0,
  error              TEXT NOT NULL DEFAULT '',
  created_at         TEXT NOT NULL DEFAULT (datetime('now'))
);

CREATE TABLE insights (
  period     TEXT PRIMARY KEY,
  content    TEXT NOT NULL,
  created_at TEXT NOT NULL DEFAULT (datetime('now'))
);
`,
	// v2: dua buku keuangan (Pribadi/Work) dan sumber pemasukan
	`
CREATE TABLE ledgers (
  id   INTEGER PRIMARY KEY AUTOINCREMENT,
  name TEXT NOT NULL,
  icon TEXT NOT NULL DEFAULT '',
  sort INTEGER NOT NULL DEFAULT 0
);
INSERT INTO ledgers (id, name, icon, sort) VALUES (1, 'Pribadi', '👤', 1), (2, 'Work', '💼', 2);

CREATE TABLE income_sources (
  id       INTEGER PRIMARY KEY AUTOINCREMENT,
  name     TEXT NOT NULL,
  icon     TEXT NOT NULL DEFAULT '',
  keywords TEXT NOT NULL DEFAULT '',
  archived INTEGER NOT NULL DEFAULT 0,
  sort     INTEGER NOT NULL DEFAULT 0
);
INSERT INTO income_sources (name, icon, keywords, sort) VALUES
  ('CMW', '🏢', 'cmw,gaji cmw,kantor', 1),
  ('Freelance', '🧑‍💻', 'freelance,fl,proyek,project,klien,client', 2);

ALTER TABLE accounts   ADD COLUMN ledger_id INTEGER NOT NULL DEFAULT 1;
ALTER TABLE categories ADD COLUMN ledger_id INTEGER NOT NULL DEFAULT 0;
UPDATE categories SET ledger_id = 1;
ALTER TABLE debts      ADD COLUMN ledger_id INTEGER NOT NULL DEFAULT 1;
ALTER TABLE transactions ADD COLUMN ledger_id INTEGER NOT NULL DEFAULT 1;
ALTER TABLE transactions ADD COLUMN income_source_id INTEGER REFERENCES income_sources(id) ON DELETE SET NULL;
UPDATE transactions SET ledger_id = COALESCE((SELECT a.ledger_id FROM accounts a WHERE a.id = transactions.account_id), 1);
CREATE INDEX idx_tx_ledger ON transactions(ledger_id, date);

CREATE TABLE budgets_new (
  id          INTEGER PRIMARY KEY AUTOINCREMENT,
  ledger_id   INTEGER NOT NULL DEFAULT 1,
  period      TEXT NOT NULL,
  category_id INTEGER NOT NULL REFERENCES categories(id) ON DELETE CASCADE,
  amount      INTEGER NOT NULL DEFAULT 0,
  due_day     INTEGER NOT NULL DEFAULT 0,
  account_id  INTEGER REFERENCES accounts(id) ON DELETE SET NULL,
  note        TEXT NOT NULL DEFAULT '',
  UNIQUE (ledger_id, period, category_id)
);
INSERT INTO budgets_new (id, ledger_id, period, category_id, amount, due_day, account_id, note)
  SELECT id, 1, period, category_id, amount, due_day, account_id, note FROM budgets;
DROP TABLE budgets;
ALTER TABLE budgets_new RENAME TO budgets;
`,
	// v3: pendapatan tertunda (mis. dana proyek ditahan Fastwork)
	`
CREATE TABLE receivables (
  id               INTEGER PRIMARY KEY AUTOINCREMENT,
  ledger_id        INTEGER NOT NULL DEFAULT 1,
  name             TEXT NOT NULL,
  client           TEXT NOT NULL DEFAULT '',
  amount           INTEGER NOT NULL,
  expected_date    TEXT NOT NULL DEFAULT '',
  income_source_id INTEGER REFERENCES income_sources(id) ON DELETE SET NULL,
  status           TEXT NOT NULL DEFAULT 'pending' CHECK (status IN ('pending','received','cancelled')),
  note             TEXT NOT NULL DEFAULT '',
  tx_id            INTEGER REFERENCES transactions(id) ON DELETE SET NULL,
  received_at      TEXT NOT NULL DEFAULT '',
  created_at       TEXT NOT NULL DEFAULT (datetime('now'))
);
CREATE INDEX idx_recv_ledger ON receivables(ledger_id, status);
`,
	// v4: nomor pesanan platform pada pendapatan tertunda (agar scan ulang tidak menggandakan)
	`ALTER TABLE receivables ADD COLUMN ref TEXT NOT NULL DEFAULT '';`,
	// v5: jenis budget "wajib" (pasti keluar tiap bulan, nominal boleh berubah),
	// terpisah dari tanggal jatuh tempo. Baris lama yang punya tanggal dianggap wajib.
	`ALTER TABLE budgets ADD COLUMN mandatory INTEGER NOT NULL DEFAULT 0;
UPDATE budgets SET mandatory = 1 WHERE due_day > 0;`,
	// v6: buku "Pribadi" → "Utama" dan "Work" → "Freelance" (hanya bila belum diganti pengguna),
	// termasuk nama bawaan akun dan kategori buku kedua.
	`UPDATE ledgers SET name = 'Utama' WHERE id = 1 AND name = 'Pribadi';
UPDATE ledgers SET name = 'Freelance', icon = '🧑‍💻' WHERE id = 2 AND name = 'Work';
UPDATE accounts SET name = 'Rekening Freelance' WHERE ledger_id = 2 AND name = 'Rekening Work';
UPDATE accounts SET name = 'Kas Freelance' WHERE ledger_id = 2 AND name = 'Kas Work';
UPDATE categories SET grp = 'Freelance' WHERE ledger_id = 2 AND grp = 'Work';
UPDATE categories SET name = 'Lain-lain Freelance' WHERE ledger_id = 2 AND name = 'Lain-lain Work';
UPDATE categories SET name = 'Pemasukan Freelance Lain' WHERE ledger_id = 2 AND name = 'Pemasukan Work Lain';`,
	// v7: email notifikasi bank yang sudah diproses (agar tidak dicatat dua kali)
	`CREATE TABLE email_imports (
  id          INTEGER PRIMARY KEY AUTOINCREMENT,
  ledger_id   INTEGER NOT NULL DEFAULT 1,
  message_id  TEXT NOT NULL UNIQUE,
  sender      TEXT NOT NULL DEFAULT '',
  subject     TEXT NOT NULL DEFAULT '',
  received_at TEXT NOT NULL DEFAULT '',
  status      TEXT NOT NULL,
  tx_ids      TEXT NOT NULL DEFAULT '',
  note        TEXT NOT NULL DEFAULT '',
  created_at  TEXT NOT NULL DEFAULT (datetime('now'))
);`,
	// v8: transaksi yang tidak dihitung di laporan/budget (saldo tetap berubah)
	`ALTER TABLE transactions ADD COLUMN excluded INTEGER NOT NULL DEFAULT 0;`,
	// v9: akun yang tidak dihitung (di luar total saldo, budget, dan laporan)
	`ALTER TABLE accounts ADD COLUMN excluded INTEGER NOT NULL DEFAULT 0;`,
}

func (s *Store) migrate(ctx context.Context) error {
	if _, err := s.DB.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS schema_version (version INTEGER NOT NULL)`); err != nil {
		return err
	}
	var v int
	err := s.DB.QueryRowContext(ctx, `SELECT version FROM schema_version`).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		if _, err := s.DB.ExecContext(ctx, `INSERT INTO schema_version (version) VALUES (0)`); err != nil {
			return err
		}
	} else if err != nil {
		return err
	}
	fresh := v == 0
	for i := v; i < len(migrations); i++ {
		tx, err := s.DB.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, migrations[i]); err != nil {
			tx.Rollback()
			return fmt.Errorf("v%d: %w", i+1, err)
		}
		if _, err := tx.ExecContext(ctx, `UPDATE schema_version SET version = ?`, i+1); err != nil {
			tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	if fresh {
		if err := s.seed(ctx); err != nil {
			return err
		}
	}
	return s.seedWork(ctx)
}

// nullInt mengubah 0 menjadi NULL.
func nullInt(v *int64) any {
	if v == nil || *v == 0 {
		return nil
	}
	return *v
}

func ptr(n sql.NullInt64) *int64 {
	if !n.Valid {
		return nil
	}
	v := n.Int64
	return &v
}

func parseDate(s string) (time.Time, error) { return time.Parse("2006-01-02", s) }
