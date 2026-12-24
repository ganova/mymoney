package ai

import (
	"strings"
	"testing"
	"time"

	"github.com/ganova/mymoney/internal/mailimport"
	"github.com/ganova/mymoney/internal/store"
)

// myBCAMail meniru struktur HTML email myBCA: tiap sel di barisnya sendiri.
func myBCAMail(rows ...string) string {
	var b strings.Builder
	b.WriteString("<html><head><title></title></head><body><div>Hello BUDI SANTOSO,<br/><br/>\r\nYou just made a transaction through myBCA.<br/>Here are the details of your transaction :</div><table>\r\n")
	for i := 0; i+1 < len(rows); i += 2 {
		b.WriteString("<tr>\r\n\t<td width=\"198\">" + rows[i] + "</td>\r\n\t<td width=\"2\">: </td>\r\n\t<td>" + rows[i+1] + "</td>\r\n</tr>\r\n")
	}
	b.WriteString("</table><div>Note(s):<br/>Fees Include VAT (if any)<br/>NPWP: 001</div></body></html>")
	return mailimport.HTMLToText(b.String())
}

func TestParseMyBCA(t *testing.T) {
	loc, _ := time.LoadLocation("Asia/Jakarta")
	st, err := store.OpenMemory(loc)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx := t.Context()
	accs, _ := st.ListAccounts(ctx)
	id := map[string]int64{}
	for _, a := range accs {
		id[a.Name] = a.ID
	}
	run := func(rows ...string) *BankEmail {
		t.Helper()
		r, err := ParseMyBCA(ctx, st, myBCAMail(rows...), id["BCA"])
		if err != nil || r == nil {
			t.Fatalf("tidak terbaca: %v %+v", err, r)
		}
		return r
	}
	cases := []struct {
		name, typ, to, cat, desc string
		amount, fee              int64
		rows                     []string
	}{
		{"qris", "expense", "", "Belanja Bulanan", "Aeon Store", 45_500, 0, []string{"Status", "Successful", "Transaction Date", "23 Dec 2026 12:46:04", "Transaction Type", "QRIS Payment", "Payment to", "AEON STORE", "Merchant Location", "Bogor (Kab), 16968, ID", "Total Payment", "IDR 45,500.00", "RRN", "1", "Reference No.", "95"}},
		{"flazz", "transfer", "Flazz", "", "Top up Flazz", 20_000, 0, []string{"Status", "Successful", "Transaction Date", "23 Dec 2026 18:53:04", "Transaction Type", "Flazz Top Up", "Flazz Card Number", "0000", "Source of Fund", "1234****60", "Top Up Amount", "IDR 20,000.00"}},
		{"va dana sendiri", "transfer", "DANA", "", "Top up DANA", 1_200_000, 0, []string{"Status", "Successful", "Transaction Date", "24 Dec 2026 16:01:36", "Transfer Type", "Transfer to BCA Virtual Account", "Name", "DNID BUXX SANXXXX", "Company/Product Name", "PT ESPAY DEBIT INDONESIA KOE / DANA", "Pay Amount", "IDR 1,200,000.00", "Total Payment", "IDR 1,200,000.00", "Description", "", "Reference No.", "95"}},
		{"va dana orang lain", "expense", "", "Lain-lain", "Top up DANA Dnid Sixx Amixxx", 50_000, 1_000, []string{"Status", "Successful", "Transaction Date", "24 Dec 2026 16:01:36", "Transfer Type", "Transfer to BCA Virtual Account", "Name", "DNID SIXX AMIXXX", "Company/Product Name", "PT ESPAY / DANA", "Pay Amount", "IDR 50,000.00", "Total Payment", "IDR 51,000.00"}},
		{"va toko, nama sendiri", "expense", "", "Lain-lain", "Klikindomaret", 41_000, 0, []string{"Status", "Successful", "Transaction Date", "21 Nov 2026 19:13:25", "Transfer Type", "Transfer to BCA Virtual Account", "Name", "BudiSantoso", "Company/Product Name", "KLIK INDOMARET PERKASA PT / KLIKINDOMARET", "Bill Total", "IDR 41,000.00", "Total Payment", "IDR 41,000.00"}},
		{"transfer bca + berita", "expense", "", "Laundry", "Laundry mei (Rudi Hartono)", 300_000, 0, []string{"Status", "Successful", "Transaction Date", "16 Dec 2026 16:56:05", "Transfer Type", "Transfer to BCA Account", "Source Currency", "IDR - Indonesian Rupiah", "Beneficiary Account", "1111", "Beneficiary Name", "RUDI HARTONO", "Transfer Amount", "IDR 300,000.00", "Remarks", "laundry mei"}},
		{"transfer bank lain + biaya", "expense", "", "Lain-lain", "Kirana Putri", 1_100_000, 6_500, []string{"Status", "Successful", "Transaction Date", "02 Dec 2026 08:38:13", "Transfer Type", "Transfer to BSI", "Beneficiary Account", "", "Beneficiary Name", "1100000/KIRANA PUTRI", "Beneficiary Bank", "BSI", "Amount", "IDR 1,100,000.00", "Fee", "IDR 6,500.00", "Remarks", "-"}},
		{"rekening sendiri belum terdaftar", "adjust", "", "", "Transfer ke rekening sendiri (Bank Jago Syariah)", -5_000_000, 2_500, []string{"Status", "Successful", "Transaction Date", "24 Dec 2026 16:23:00", "Transfer Type", "Transfer to BANK JAGO SYARIAH", "Beneficiary Name", "BUDI SANTOSO,S.KOM", "Beneficiary Bank", "BANK JAGO SYARIAH", "Amount", "IDR 5,000,000.00", "Fee", "IDR 2,500.00"}},
		{"kartu kredit: yang dibayar, bukan tagihan", "expense", "", "Cicilan & Paylater", "Bayar Credit Card & Paylater - BCA", 100_000, 0, []string{"Status", "Successful", "Transaction Date", "15 Dec 2026 08:55:20", "Transaction Type", "Credit Card &amp; Paylater - BCA", "Name", "**DI ***OSO", "Total Bill", "IDR 900,000.00", "Total Payment", "IDR 100,000.00", "Remaining Bill", "IDR 800,000.00"}},
		{"tarik tunai", "transfer", "Tunai", "", "Tarik tunai", 250_000, 0, []string{"Status", "Successful", "Transaction Date", "12 Dec 2026 19:25:30", "Transfer Type", "Cardless - Withdraw Cash", "Amount", "IDR 250,000.00", "Phone No.", "0812"}},
		{"qris transfer", "expense", "", "Lain-lain", "Dewi Lestari", 40_000, 0, []string{"Status", "Successful", "Transaction Date", "20 Dec 2026 20:18:13", "Type of Transaction", "QRIS Transfer", "Beneficiary Name", "DEWI LESTARI", "Sender Name", "BUDI SANTOSO", "Amount", "IDR 40,000.00", "Fee", "-", "Total Transfer", "-", "Remarks", "", "Reference No.", "95"}},
	}
	for _, c := range cases {
		r := run(c.rows...)
		want := 1
		if c.fee > 0 {
			want = 2
		}
		if len(r.Txs) != want {
			t.Fatalf("%s: %+v", c.name, r)
		}
		x := r.Txs[0]
		cat := ""
		if x.CategoryID != nil {
			k, _ := st.GetCategory(ctx, *x.CategoryID)
			cat = k.Name
		}
		if x.Type != c.typ || x.Amount != c.amount || x.Description != c.desc || cat != c.cat || x.AccountID != id["BCA"] {
			t.Errorf("%s: %s %d %q kategori %q", c.name, x.Type, x.Amount, x.Description, cat)
		}
		if c.to != "" && (x.ToAccountID == nil || *x.ToAccountID != id[c.to]) {
			t.Errorf("%s: tujuan %v", c.name, x.ToAccountID)
		}
		if c.fee > 0 && (r.Txs[1].Amount != c.fee || r.Txs[1].Type != "expense") {
			t.Errorf("%s: biaya %+v", c.name, r.Txs[1])
		}
		if _, err := st.CreateTransactions(ctx, r.Txs); err != nil {
			t.Errorf("%s: simpan: %v", c.name, err)
		}
	}
	if r := run("Status", "Failed", "Transaction Date", "13 Dec 2026 11:41:01", "Transaction Type", "Flazz Top Up", "Top Up Amount", "IDR 50,000.00"); len(r.Txs) != 0 || r.Note == "" {
		t.Fatalf("transaksi gagal tidak boleh dicatat: %+v", r)
	}
	// setelah akun Jago dibuat, transfer ke sana menjadi transfer biasa (walau di buku lain)
	jago, err := st.CreateAccount(store.WithLedger(ctx, 2), store.Account{Name: "Jago", Type: "bank"})
	if err != nil {
		t.Fatal(err)
	}
	r := run("Status", "Successful", "Transaction Date", "24 Dec 2026 16:23:00", "Transfer Type", "Transfer to BANK JAGO SYARIAH", "Beneficiary Name", "BUDI SANTOSO,S.KOM", "Beneficiary Bank", "BANK JAGO SYARIAH", "Amount", "IDR 5,000,000.00")
	if x := r.Txs[0]; x.Type != "transfer" || x.ToAccountID == nil || *x.ToAccountID != jago.ID || x.Amount != 5_000_000 || x.Date != "2026-12-24" {
		t.Fatalf("transfer ke Jago: %+v", x)
	}
	// promo dari pengirim BCA bukan transaksi
	promo := "Dear Nasabah,\nDapatkan cashback sebesar Rp 500.000 dengan minimal transaksi Rp 2.000.000.\nTotal hadiah Rp 1 miliar"
	if d, _ := ParseEmailOffline(ctx, st, "Penawaran Menarik", promo, time.Now(), id["BCA"], "email"); len(d) != 0 {
		t.Fatalf("promo tercatat: %+v", d)
	}
	if isOwner("BUDI SANTOSO", "BUDI RAHMAN") || isOwner("BUDI SANTOSO", "XXXX XXXXXXX") {
		t.Fatal("nama lain dianggap pemilik")
	}
}
