package ai

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/ganova/mymoney/internal/money"
	"github.com/ganova/mymoney/internal/store"
)

// BankEmail adalah hasil baca email myBCA ("Internet Transaction Journal" dan
// "Cash Withdrawal Successful"). Formatnya tabel "label : nilai" yang tetap,
// jadi nominal, tanggal, status dan jenis dibaca pasti tanpa AI.
type BankEmail struct {
	Txs []store.Transaction // transaksi utama, lalu biaya admin bila ada
	// Guess: kategori transaksi utama belum diketahui (dipakai "Lain-lain");
	// pemanggil boleh meminta tebakan AI.
	Guess bool
	Note  string // alasan bila Txs kosong, atau keterangan jenis
}

// label pada email myBCA (huruf kecil)
var myBCALabels = map[string]bool{}

func init() {
	for _, l := range []string{
		"status", "transaction date", "transfer type", "transaction type", "type of transaction", "source of fund", "source currency",
		"beneficiary account", "beneficiary name", "beneficiary bank", "beneficiary account no.", "beneficiary pan", "beneficiary email",
		"save to beneficiary list", "transfer currency", "transfer amount", "exchange rate", "amount", "fee", "total transfer", "transfer method",
		"remarks", "transaction purpose", "reference no.", "payment to", "merchant location", "acquirer", "merchant pan", "terminal id",
		"customer pan", "total payment", "rrn", "tip", "flazz card number", "top up amount", "sender name", "card no. / customer no.", "name",
		"total bill", "bill total", "remaining bill", "bca virtual account no.", "company/product name", "pay amount", "description",
		"phone no.", "atm code", "customer no.", "payment amount", "admin fee",
	} {
		myBCALabels[l] = true
	}
}

// myBCAFields membaca pasangan label–nilai. Label dan nilai bisa berada di satu
// baris ("Fee : IDR 2,500.00") atau, setelah HTML dibersihkan, di baris berbeda.
func myBCAFields(text string) map[string]string {
	out := map[string]string{}
	cur := ""
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		label, rest := strings.ToLower(line), ""
		if i := strings.Index(line, ":"); i > 0 {
			label, rest = strings.ToLower(strings.TrimSpace(line[:i])), strings.TrimSpace(line[i+1:])
		}
		if myBCALabels[label] {
			cur = label
			if _, dup := out[cur]; dup {
				cur = "" // hanya kemunculan pertama
			} else if rest != "" {
				out[cur] = rest
				cur = ""
			}
			continue
		}
		if cur != "" {
			if v := strings.TrimSpace(strings.TrimLeft(line, ": ")); v != "" {
				out[cur] = v
				cur = ""
			}
		}
	}
	for k, v := range out {
		if v == "-" {
			delete(out, k)
		}
	}
	return out
}

var (
	greetingName  = regexp.MustCompile(`(?im)^\s*(?:hello|hi|dear|halo)\s+([^,\n]{3,60}),`)
	leadingNumber = regexp.MustCompile(`^\d+\s*/\s*`)
	nameSep       = regexp.MustCompile(`[^A-Z*]+`)
)

// isOwner melaporkan apakah nama penerima adalah pemilik rekening. Nama bisa
// disamarkan bank ("ABDXX GHAXXX"), disambung ("AbdulGhanni") atau bergelar.
func isOwner(owner, name string) bool {
	o := strings.Fields(nameSep.ReplaceAllString(strings.ToUpper(owner), " "))
	n := strings.Fields(nameSep.ReplaceAllString(strings.ToUpper(name), " "))
	if len(o) == 0 || len(n) == 0 {
		return false
	}
	same := func(want, got string) bool {
		if len(want) != len(got) {
			return false
		}
		known := 0
		for i := range want {
			switch {
			case want[i] == got[i]:
				known++
			case got[i] == 'X' || got[i] == '*':
			default:
				return false
			}
		}
		return known >= min(2, len(want))
	}
	joined := strings.Join(o, "")
	for i := range n {
		if len(o) > 1 && same(joined, n[i]) {
			return true
		}
		if i+len(o) > len(n) {
			continue
		}
		ok := true
		for j := range o {
			if !same(o[j], n[i+j]) {
				ok = false
				break
			}
		}
		if ok {
			return true
		}
	}
	return false
}

func idr(s string) int64 {
	if !strings.HasPrefix(strings.ToUpper(s), "IDR") && !strings.HasPrefix(strings.ToUpper(s), "RP") {
		return 0
	}
	v, _ := money.Parse(strings.TrimLeft(s, "IDRPidrp. "))
	return v
}

// matchAccount mencari akun aktif yang nama/aliasnya disebut di text.
func matchAccount(accs []store.Account, text, typ string, exclude int64) *store.Account {
	low := strings.ToLower(text)
	for i, a := range accs {
		if a.Archived || a.ID == exclude || typ != "" && a.Type != typ {
			continue
		}
		for _, n := range append([]string{strings.ToLower(a.Name)}, strings.Split(a.Aliases, ",")...) {
			n = strings.TrimSpace(n)
			if len(n) >= 3 && n != "transfer" && n != "debit" && n != "qris" && n != "atm" && containsWord(low, n) {
				return &accs[i]
			}
		}
	}
	return nil
}

// ParseMyBCA membaca email transaksi myBCA. Mengembalikan nil bila teks bukan
// format tersebut (pemanggil memakai pembaca umum).
func ParseMyBCA(ctx context.Context, st *store.Store, text string, accountID int64) (*BankEmail, error) {
	f := myBCAFields(text)
	kind := f["transaction type"]
	for _, k := range []string{"transfer type", "type of transaction"} {
		if kind == "" {
			kind = f[k]
		}
	}
	if f["status"] == "" || f["transaction date"] == "" || kind == "" {
		return nil, nil
	}
	if !strings.HasPrefix(strings.ToLower(f["status"]), "success") {
		return &BankEmail{Note: "transaksi tidak berhasil di BCA (status: " + f["status"] + ")"}, nil
	}
	when := strings.Fields(f["transaction date"])
	if len(when) < 3 {
		return nil, nil
	}
	day, err := time.Parse("2 Jan 2006", strings.Join(when[:3], " "))
	if err != nil {
		return nil, nil
	}

	// nominal pokok; total dipakai bila hanya itu yang ada (QRIS, kartu kredit).
	// "Total Bill"/"Bill Total" adalah tagihan, bukan yang dibayar.
	var amount int64
	for _, k := range []string{"transfer amount", "pay amount", "payment amount", "amount", "top up amount", "total payment"} {
		if amount = idr(f[k]); amount > 0 {
			break
		}
	}
	if amount <= 0 {
		return nil, nil
	}
	fee := idr(f["fee"]) + idr(f["admin fee"])
	if total := max(idr(f["total payment"]), idr(f["total transfer"])); fee == 0 && total > amount {
		fee = total - amount
	}

	c, err := LoadContext(ctx, st)
	if err != nil {
		return nil, err
	}
	src := accountID
	if _, ok := c.accByID[src]; !ok {
		src = c.Settings.DefaultAccountID
		if a := matchAccount(c.Accounts, "bca", "bank", 0); a != nil {
			src = a.ID
		}
	}
	// rekening sendiri bisa berada di buku lain
	all := append([]store.Account{}, c.Accounts...)
	if ls, err := st.ListLedgers(ctx); err == nil {
		for _, l := range ls {
			if l.ID != store.LedgerID(ctx) {
				if more, err := st.ListAccounts(store.WithLedger(ctx, l.ID)); err == nil {
					all = append(all, more...)
				}
			}
		}
	}

	owner := ""
	if m := greetingName.FindStringSubmatch(text); m != nil {
		owner = m[1]
	}
	low := strings.ToLower(kind)
	company := f["company/product name"]
	remarks := f["remarks"]
	if remarks == "" {
		remarks = f["description"]
	}
	t := store.Transaction{Type: "expense", Amount: amount, Date: day.Format("2006-01-02"), AccountID: src, Source: "email", Note: remarks}
	toAccount := func(a *store.Account, desc string) {
		t.Type, t.ToAccountID, t.Description = "transfer", &a.ID, desc
	}
	res := &BankEmail{Note: kind}
	who := titleCase(leadingNumber.ReplaceAllString(f["beneficiary name"], ""))

	switch {
	case strings.Contains(low, "flazz"):
		t.Description = "Top up Flazz"
		if a := matchAccount(all, "flazz", "", src); a != nil {
			toAccount(a, "Top up "+a.Name)
		}
	case strings.Contains(low, "withdraw"):
		t.Description = "Tarik tunai"
		for i, a := range c.Accounts {
			if a.Type == "cash" && !a.Archived {
				toAccount(&c.Accounts[i], "Tarik tunai")
				break
			}
		}
	case strings.Contains(low, "credit card") || strings.Contains(low, "paylater"):
		t.Description = "Bayar " + kind
		var cards []*store.Account
		for i, a := range all {
			if a.Type == "credit" && !a.Archived {
				cards = append(cards, &all[i])
			}
		}
		if len(cards) == 1 {
			toAccount(cards[0], "Bayar "+cards[0].Name)
		}
	case strings.Contains(low, "virtual account"):
		if i := strings.LastIndex(company, "/"); i >= 0 && strings.TrimSpace(company[i+1:]) != "" {
			company = company[i+1:] // "PT ESPAY … / DANA" → "DANA"
		}
		t.Description = titleCase(company)
		if t.Description == "" {
			t.Description = "Virtual Account"
		}
		// top up e-wallet milik sendiri = transfer; milik orang lain = pengeluaran
		if a := matchAccount(all, company, "ewallet", src); a != nil {
			if isOwner(owner, f["name"]) {
				toAccount(a, "Top up "+a.Name)
			} else {
				t.Description = "Top up " + a.Name + " " + titleCase(f["name"])
			}
		}
	case f["payment to"] != "":
		t.Description = titleCase(f["payment to"])
	default:
		if remarks != "" {
			r := []rune(remarks)
			t.Description, t.Note = strings.ToUpper(string(r[:1]))+string(r[1:]), ""
			if who != "" {
				t.Description += " (" + who + ")"
			}
		} else {
			t.Description = who
		}
		if t.Description == "" {
			t.Description = kind
		}
		if isOwner(owner, f["beneficiary name"]) {
			bank := f["beneficiary bank"]
			if bank == "" {
				bank = "bca"
			}
			if a := matchAccount(all, bank, "", src); a != nil {
				toAccount(a, "Transfer ke "+a.Name)
			} else {
				// bukan pengeluaran, tetapi uangnya memang keluar dari akun ini
				t.Type, t.Amount = "adjust", -amount
				t.Description = "Transfer ke rekening sendiri (" + titleCase(bank) + ")"
				t.Note = "Rekening tujuan belum ada di MyMoney. Tambahkan akunnya agar tercatat sebagai transfer."
			}
		}
	}

	if t.Type == "expense" {
		d := t2draft(t)
		probe := t.Description + " " + remarks + " " + company
		if strings.Contains(low, "paylater") || strings.Contains(low, "credit card") {
			probe += " kartu kredit"
		}
		c.categorize(ctx, st, &d, probe)
		res.Guess = d.CategoryID == nil
		d = c.Sanitize(d, "email") // tanpa kategori → "Lain-lain"
		t.CategoryID, t.DebtID = d.CategoryID, d.DebtID
	}
	t.Raw = fmt.Sprintf("%s; %s; ref %s", kind, f["transaction date"], f["reference no."])
	res.Txs = []store.Transaction{t}
	if fee > 0 {
		d := Draft{Type: "expense", Amount: fee, Date: t.Date, AccountID: src, Description: "Biaya admin transfer"}
		c.categorize(ctx, st, &d, "biaya admin")
		d = c.Sanitize(d, "email")
		x := d.Transaction()
		x.Raw = t.Raw
		res.Txs = append(res.Txs, x)
	}
	return res, nil
}

func t2draft(t store.Transaction) Draft {
	return Draft{Type: t.Type, Amount: t.Amount, Date: t.Date, AccountID: t.AccountID, Description: t.Description, Note: t.Note}
}

// categorize menebak kategori dari aturan yang dipelajari, lalu kata kunci.
func (c *Context) categorize(ctx context.Context, st *store.Store, d *Draft, text string) {
	if r := st.MatchRule(ctx, text); r != nil && r.Type == d.Type && r.CategoryID != nil {
		d.CategoryID = r.CategoryID
		return
	}
	low, best := strings.ToLower(text), 0
	for _, cat := range c.Categories {
		if cat.Archived || cat.Kind != d.Type {
			continue
		}
		for _, kw := range append([]string{strings.ToLower(cat.Name)}, strings.Split(cat.Keywords, ",")...) {
			kw = strings.TrimSpace(kw)
			if len(kw) >= 3 && len(kw) > best && containsWord(low, kw) {
				id := cat.ID
				d.CategoryID, best = &id, len(kw)
			}
		}
	}
}
