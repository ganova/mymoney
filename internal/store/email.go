package store

import (
	"context"
	"time"
)

// EmailImport mencatat satu email notifikasi yang sudah diproses.
type EmailImport struct {
	ID         int64  `json:"id"`
	LedgerID   int64  `json:"ledger_id"`
	MessageID  string `json:"message_id"`
	Sender     string `json:"sender"`
	Subject    string `json:"subject"`
	ReceivedAt string `json:"received_at"`
	Status     string `json:"status"` // tersimpan | duplikat | dilewati | gagal
	TxIDs      string `json:"tx_ids"` // id transaksi, dipisah koma
	Note       string `json:"note"`
	CreatedAt  string `json:"created_at"`
}

// HasEmailImport melaporkan apakah email ini sudah pernah diproses.
func (s *Store) HasEmailImport(ctx context.Context, messageID string) bool {
	var id int64
	err := s.DB.QueryRowContext(ctx, `SELECT id FROM email_imports WHERE message_id = ?`, messageID).Scan(&id)
	return err == nil
}

// AddEmailImport menyimpan hasil pemrosesan email.
func (s *Store) AddEmailImport(ctx context.Context, e EmailImport) error {
	_, err := s.DB.ExecContext(ctx, `INSERT INTO email_imports (ledger_id, message_id, sender, subject, received_at, status, tx_ids, note)
		VALUES (?,?,?,?,?,?,?,?) ON CONFLICT(message_id) DO NOTHING`,
		e.LedgerID, e.MessageID, e.Sender, e.Subject, e.ReceivedAt, e.Status, e.TxIDs, e.Note)
	return err
}

// ListEmailImports mengembalikan riwayat terbaru (semua buku).
func (s *Store) ListEmailImports(ctx context.Context, limit int) ([]EmailImport, error) {
	if limit <= 0 || limit > 500 {
		limit = 50
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT id, ledger_id, message_id, sender, subject, received_at, status, tx_ids, note, created_at
		FROM email_imports ORDER BY received_at DESC, id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []EmailImport{}
	for rows.Next() {
		var e EmailImport
		if err := rows.Scan(&e.ID, &e.LedgerID, &e.MessageID, &e.Sender, &e.Subject, &e.ReceivedAt, &e.Status, &e.TxIDs, &e.Note, &e.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// DeleteEmailImport menghapus catatan agar email diproses ulang pada
// pemeriksaan berikutnya (transaksi yang sudah dibuat tidak ikut terhapus).
func (s *Store) DeleteEmailImport(ctx context.Context, id int64) error {
	res, err := s.DB.ExecContext(ctx, `DELETE FROM email_imports WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// FindManualDuplicate mencari catatan pengguna (bukan dari email) untuk
// transaksi yang sama: akun dan nominal sama, tanggal berselisih maksimal 2
// hari. Setiap catatan hanya bisa dipasangkan dengan satu email, sehingga dua
// transaksi kembar (mis. parkir Rp5.000 dua kali) tetap tercatat dua-duanya.
func (s *Store) FindManualDuplicate(ctx context.Context, t Transaction) int64 {
	d, err := time.Parse("2006-01-02", t.Date)
	if err != nil {
		return 0
	}
	// uang keluar bisa dicatat pengguna sebagai pengeluaran atau transfer
	types := "'expense','transfer'"
	amount := t.Amount
	if t.Type == "income" {
		types = "'income'"
	} else if t.Type == "adjust" {
		amount = -amount
	}
	var id int64
	err = s.DB.QueryRowContext(ctx, `SELECT t.id FROM transactions t
		WHERE t.ledger_id = ? AND t.account_id = ? AND t.source != 'email' AND t.type IN (`+types+`) AND t.amount = ?
		  AND t.date BETWEEN ? AND ?
		  AND NOT EXISTS (SELECT 1 FROM email_imports e WHERE ',' || e.tx_ids || ',' LIKE '%,' || t.id || ',%')
		ORDER BY abs(julianday(t.date) - julianday(?)), t.id LIMIT 1`,
		LedgerID(ctx), t.AccountID, amount, d.AddDate(0, 0, -2).Format("2006-01-02"), d.AddDate(0, 0, 2).Format("2006-01-02"), t.Date).Scan(&id)
	if err != nil {
		return 0
	}
	return id
}
