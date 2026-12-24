<script lang="ts">
  import type { Dashboard, Budget, Outlook } from '../lib/types';
  import { app, ui, cat, source, openTx, askAssistant, setDock, toastError } from '../lib/state.svelte';
  import { api, qs } from '../lib/api';
  import { go } from '../lib/router.svelte';
  import { rp, rpc, rpShort, pct, greeting, shortDate, markdown } from '../lib/format';
  import Icon from '../components/Icon.svelte';
  import TxItem from '../components/TxItem.svelte';
  import DailyBars from '../components/DailyBars.svelte';
  import CategoryBars from '../components/CategoryBars.svelte';

  let periodKey = $state(app.period?.key ?? '');
  let d = $state<Dashboard | null>(null);
  let loading = $state(true);
  let text = $state('');
  let fileInput: HTMLInputElement | undefined = $state();
  let insight = $state<{ content: string; created_at: string } | null>(null);
  let insightBusy = $state(false);
  let outlook = $state<Outlook | null>(null);

  $effect(() => {
    app.dataVersion;
    const key = periodKey;
    const ctrl = new AbortController();
    loading = true;
    api
      .get<Dashboard>('/dashboard' + qs({ period: key }), ctrl.signal)
      .then((r) => (d = r))
      .catch((e) => e.name !== 'AbortError' && toastError(e))
      .finally(() => (loading = false));
    api
      .get<Outlook>('/outlook?months=3', ctrl.signal)
      .then((r) => (outlook = r))
      .catch(() => {});
    api
      .get<{ insight: typeof insight }>('/ai/insight' + qs({ period: key }), ctrl.signal)
      .then((r) => (insight = r.insight))
      .catch(() => {});
    return () => ctrl.abort();
  });

  const bills = $derived((d?.budgets ?? []).filter((b) => b.kind === 'expense' && b.mandatory).sort((a, b) => (a.due_date ?? '9').localeCompare(b.due_date ?? '9')));
  const topBudgets = $derived(
    (d?.budgets ?? [])
      .filter((b) => b.kind === 'expense' && !b.mandatory && b.amount > 0)
      .sort((a, b) => b.actual / b.amount - a.actual / a.amount)
      .slice(0, 4),
  );
  const accounts = $derived((d?.accounts ?? []).filter((a) => !a.archived));
  const filled = $derived(accounts.filter((a) => a.balance !== 0));
  const dockVisible = $derived(ui.desktop && ui.dock);
  let allAlerts = $state(false);
  const hasBudget = $derived((d?.plan_expense ?? 0) > 0);
  const expDelta = $derived(d && d.prev_expense ? Math.round(((d.expense - d.prev_expense) / d.prev_expense) * 100) : null);
  const todayPct = $derived(d && d.daily_allowance ? Math.min(100, pct(d.spent_today, d.daily_allowance)) : 0);

  function submit(e: Event) {
    e.preventDefault();
    const t = text.trim();
    if (!t) return ui.desktop ? setDock(true) : go('/ai');
    text = '';
    askAssistant(t, (q) => go('/ai', { q }));
  }

  function pickFiles(e: Event) {
    const files = Array.from((e.currentTarget as HTMLInputElement).files ?? []);
    if (!files.length) return;
    ui.pendingScan = files;
    if (ui.desktop) setDock(true);
    else go('/ai');
  }

  // kategori pengeluaran teratas (kartu khusus layar lebar)
  const topCats = $derived(
    (d?.by_category ?? [])
      .filter((c) => c.kind === 'expense')
      .slice(0, 6)
      .map((c) => {
        const x = cat(c.category_id);
        return { key: String(c.category_id ?? 0), icon: x?.icon ?? '📌', label: x?.name ?? 'Tanpa kategori', total: c.total, count: c.count };
      }),
  );

  function payBill(b: Budget) {
    const c = cat(b.category_id);
    openTx({
      preset: {
        type: 'expense', category_id: b.category_id, amount: Math.max(b.amount - b.actual, 0),
        account_id: b.account_id ?? app.settings.default_account_id, description: c?.name ?? '', source: 'bill',
      },
    });
  }

  async function genInsight() {
    insightBusy = true;
    try {
      const r = await api.post<{ insight: typeof insight }>('/ai/insight' + qs({ period: periodKey }));
      insight = r.insight;
    } catch (e) {
      toastError(e);
    } finally {
      insightBusy = false;
    }
  }

  function billStatus(b: Budget): { cls: string; text: string } {
    if (b.actual >= b.amount) return { cls: 'good', text: '✓ Lunas' };
    if (b.actual > 0) return { cls: 'warn', text: 'Sebagian' };
    if (d?.is_current && b.due_date && b.due_date < d.today) return { cls: 'bad', text: '⏰ Lewat' };
    return { cls: '', text: b.due_date ? shortDate(b.due_date) : 'Belum' };
  }
</script>

{#snippet hero(d: Dashboard)}
  <!-- Kartu utama -->
  <section class="card hero" class:dim={loading}>
    {#if d.weekly && d.weekly.weeks.length}
      {@const w = d.weekly}
      {@const cur = w.weeks.find((x) => x.current)}
      {#if cur && d.is_current}
        {@const wp = cur.allowance > 0 ? Math.min(100, pct(cur.spent, cur.allowance)) : cur.spent > 0 ? 100 : 0}
        <div class="small muted">Jatah minggu ke-{cur.index} · {shortDate(cur.start)} – {shortDate(cur.end)}</div>
        <div class="big num" class:bad={cur.remaining < 0}>{rp(cur.remaining)}</div>
        <div class="row between small">
          <span class="text-2">Terpakai <strong class="num">{rp(cur.spent)}</strong> dari {rp(cur.allowance)}</span>
          {#if cur.remaining < 0}<span class="badge bad">Lewat {rp(-cur.remaining)}</span>{/if}
        </div>
        <div class="meter" class:over={cur.remaining < 0}><i style:width="{wp}%"></i></div>
        <div class="row between tiny muted foot">
          <span>{cur.remaining > 0 ? `${rp(cur.daily_left)}/hari` : 'Jatah minggu ini habis'}</span>
          <span>{cur.days_left} hari lagi di minggu ini</span>
        </div>
        {#if cur.carry !== 0}
          <div class="tiny" class:good={cur.carry > 0} class:bad={cur.carry < 0}>
            {cur.carry > 0 ? `Termasuk sisa minggu lalu +${rpShort(cur.carry)}` : `Termasuk kekurangan minggu lalu −${rpShort(-cur.carry)}`}
          </div>
        {/if}
      {:else}
        <div class="small muted">Uang fleksibel {d.period.label}</div>
        <div class="big num">{rp(w.pool)}</div>
        <div class="small text-2">Terpakai <strong class="num">{rp(w.spent)}</strong> · sisa {rp(w.remaining)}</div>
      {/if}
      <div class="weeks">
        {#each w.weeks as wk (wk.index)}
          <div class="wk" class:cur={wk.current} class:past={wk.past} class:over={wk.remaining < 0}>
            <div class="tiny muted">Mgg {wk.index}</div>
            <div class="num wv">{rpShort(wk.allowance)}</div>
            <div class="tiny" class:bad={wk.remaining < 0}>{wk.current || wk.past ? (wk.remaining < 0 ? `−${rpShort(-wk.remaining)}` : `sisa ${rpShort(wk.remaining)}`) : `${wk.days} hari`}</div>
          </div>
        {/each}
      </div>
      <div class="tiny muted">Pendapatan {rpc(w.income)} − wajib {rpc(w.mandatory)} = {rpc(w.pool)} dibagi per hari ({rpc(w.daily_rate)}/hari)</div>
    {:else if hasBudget && d.is_current}
      <div class="small muted">Jatah aman per hari</div>
      <div class="big num">{rp(d.daily_allowance)}</div>
      <div class="row between small">
        <span class="text-2">Hari ini terpakai <strong class="num">{rp(d.spent_today)}</strong></span>
        {#if d.spent_today > d.daily_allowance && d.daily_allowance > 0}
          <span class="badge bad">Lewat {rp(d.spent_today - d.daily_allowance)}</span>
        {/if}
      </div>
      <div class="meter" class:over={d.spent_today > d.daily_allowance}><i style:width="{todayPct}%"></i></div>
      <div class="row between tiny muted foot">
        <span>Sisa uang fleksibel {rp(d.flex_remaining)}</span>
        <span>{d.days_left} hari lagi</span>
      </div>
    {:else}
      <div class="small muted">Total saldo semua akun</div>
      <div class="big num">{rp(d.total_balance)}</div>
      {#if d.debt_remaining > 0 || d.credit_balance < 0}
        <div class="small text-2">Utang/cicilan tersisa {rp(d.debt_remaining - Math.min(d.credit_balance, 0))}</div>
      {/if}
      {#if !hasBudget}
        <button class="link small cta" onclick={() => go('/budget')}>Atur budget untuk dapat jatah harian otomatis →</button>
      {/if}
    {/if}
  </section>
{/snippet}

{#snippet kpis(d: Dashboard)}
  <!-- KPI -->
  <section class="kpis">
    <div class="card kpi">
      <div class="tiny muted">Pemasukan</div>
      <div class="v num good">{rpc(d.income)}</div>
      {#if d.plan_income}<div class="tiny muted">dari {rpc(d.plan_income)}</div>{/if}
    </div>
    <div class="card kpi">
      <div class="tiny muted">Pengeluaran</div>
      <div class="v num">{rpc(d.expense)}</div>
      {#if expDelta !== null}
        <div class="tiny" class:bad={expDelta > 0} class:good={expDelta <= 0}>{expDelta > 0 ? '▲' : '▼'} {Math.abs(expDelta)}% vs lalu</div>
      {/if}
    </div>
    <div class="card kpi">
      <div class="tiny muted">Selisih</div>
      <div class="v num" class:bad={d.net < 0}>{rpc(d.net)}</div>
      {#if d.plan_expense}<div class="tiny muted">budget {pct(d.budget_spent, d.plan_expense)}%</div>{/if}
    </div>
    {#if ui.desktop}
      <button class="card kpi" onclick={() => go('/accounts')}>
        <div class="tiny muted">Total saldo</div>
        <div class="v num" class:bad={d.total_balance < 0}>{rpc(d.total_balance)}</div>
        <div class="tiny muted">{accounts.length} akun{d.debt_remaining > 0 ? ` · utang ${rpc(d.debt_remaining)}` : ''}</div>
      </button>
    {/if}
  </section>
{/snippet}

{#snippet sources(d: Dashboard)}
  {#if d.income_by_source?.length}
    <section class="card">
      <div class="card-title">Pemasukan per sumber</div>
      <div class="stack top">
        {#each d.income_by_source as s (s.source_id ?? 0)}
          {@const x = source(s.source_id)}
          <div class="row">
            <span class="ic">{x?.icon ?? '💵'}</span>
            <span class="grow">{x?.name ?? 'Tanpa sumber'} <span class="tiny muted">{s.count}x</span></span>
            <span class="num small good">+{rp(s.total)}</span>
          </div>
        {/each}
      </div>
    </section>
  {/if}
{/snippet}

{#snippet ahead(d: Dashboard)}
  {#if outlook && (outlook.pending_count > 0 || outlook.debt_remaining > 0)}
    <section class="card">
      <div class="card-title">Ke depan <button onclick={() => go('/pending')}>Detail</button></div>
      <div class="stack fwd">
        {#if outlook.pending_count > 0}
          <div class="row between"><span>⏳ Pendapatan tertunda</span><span class="num bold good">{rp(outlook.pending_total)}</span></div>
        {/if}
        {#if outlook.debt_remaining > 0}
          <button class="row between" onclick={() => go('/debts')}>
            <span>💳 Sisa utang{outlook.debt_monthly ? ` · ${rp(outlook.debt_monthly)}/bln` : ''}</span><span class="num bold">{rp(outlook.debt_remaining)}</span>
          </button>
        {/if}
      </div>
    </section>
  {/if}
{/snippet}

{#snippet alerts(d: Dashboard)}
  {#if d.alerts.length}
    <section class="stack alerts">
      {#each ui.desktop && !allAlerts ? d.alerts.slice(0, 4) : d.alerts as a, i (i)}
        <div class="alert {a.level}"><span>{a.icon}</span><span class="grow small">{a.text}</span></div>
      {/each}
      {#if ui.desktop && d.alerts.length > 4}
        <button class="link tiny more" onclick={() => (allAlerts = !allAlerts)}>{allAlerts ? 'Ringkas' : `+${d.alerts.length - 4} peringatan lagi`}</button>
      {/if}
    </section>
  {/if}
{/snippet}

{#snippet billsCard(d: Dashboard)}
  {#if bills.length}
    <section class="card">
      <div class="card-title">Tagihan periode ini <span class="tiny">{rp(d.bills_paid)} / {rp(d.bills_total)}</span></div>
      <div class="bills">
        {#each bills as b (b.id)}
          {@const st = billStatus(b)}
          {@const c = cat(b.category_id)}
          <div class="bill row">
            <div class="bubble sm">{c?.icon ?? '🧾'}</div>
            <div class="grow">
              <div class="ellipsis">{c?.name}</div>
              <div class="tiny muted num">{#if ui.desktop && b.actual > 0 && b.actual < b.amount}<span title="Dibayar {rp(b.actual)} dari {rp(b.amount)}">sisa {rp(b.amount - b.actual)}</span>{:else}{rp(b.amount)}{b.actual > 0 && b.actual < b.amount ? ` · dibayar ${rp(b.actual)}` : ''}{/if}</div>
            </div>
            {#if b.actual < b.amount && d.is_current}
              <span class="badge {st.cls}">{st.text}</span>
              <button class="btn sm primary" onclick={() => payBill(b)}>Bayar</button>
            {:else}
              <span class="badge {st.cls}">{st.text}</span>
            {/if}
          </div>
        {/each}
      </div>
    </section>
  {/if}
{/snippet}

{#snippet budgetsCard(d: Dashboard)}
  {#if topBudgets.length}
    <section class="card">
      <div class="card-title">Budget fleksibel <button onclick={() => go('/budget', { period: periodKey })}>Semua</button></div>
      <div class="stack">
        {#each topBudgets as b (b.id)}
          {@const c = cat(b.category_id)}
          {@const p = pct(b.actual, b.amount)}
          <button class="bud" onclick={() => go('/tx', { period: periodKey, category: b.category_id })}>
            <div class="row between small">
              <span class="row ellipsis"><span>{c?.icon}</span> {c?.name}</span>
              <span class="num"><strong>{rp(b.actual)}</strong> <span class="muted">/ {rp(b.amount)}</span></span>
            </div>
            <div class="meter" class:over={b.actual > b.amount}><i style:width="{Math.min(p, 100)}%"></i></div>
            <div class="tiny" class:bad={b.actual > b.amount} class:muted={b.actual <= b.amount}>
              {b.actual > b.amount ? `Lewat ${rp(b.actual - b.amount)}` : `Sisa ${rp(b.amount - b.actual)} · ${p}%`}
            </div>
          </button>
        {/each}
      </div>
    </section>
  {/if}
{/snippet}

{#snippet catsCard(d: Dashboard)}
  {#if topCats.length}
    <section class="card desk-only">
      <div class="card-title">Pengeluaran per kategori <button onclick={() => go('/reports', { period: periodKey })}>Laporan</button></div>
      <CategoryBars items={topCats} total={d.expense} onpick={(k) => go('/tx', { period: periodKey, category: k === '0' ? undefined : k })} />
    </section>
  {/if}
{/snippet}

{#snippet accountsRow(d: Dashboard)}
  <section>
    <div class="section-label row between"><span>Akun</span><button class="link small" onclick={() => go('/accounts')}>Kelola</button></div>
    <div class="accs">
      <div class="acc total">
        <div class="tiny">Total</div>
        <div class="bold num">{rp(d.total_balance)}</div>
      </div>
      {#each accounts as a (a.id)}
        <button class="acc" onclick={() => go('/tx', { account: a.id })}>
          <div class="tiny muted ellipsis">{a.icon} {a.name}{#if a.excluded}<span title="Tidak dihitung di total"> 🚫</span>{/if}</div>
          <div class="bold num" class:bad={a.balance < 0}>{rp(a.balance)}</div>
        </button>
      {/each}
    </div>
  </section>
{/snippet}

{#snippet dailyCard(d: Dashboard)}
  {#if d.daily.length}
    <section class="card">
      <div class="card-title">Pengeluaran harian</div>
      <DailyBars daily={d.daily} today={d.today} allowance={d.is_current ? d.daily_allowance : 0} height={120} />
    </section>
  {/if}
{/snippet}

{#snippet recentList(d: Dashboard)}
  <section class="recent">
    <div class="section-label row between"><span>Transaksi terakhir</span><button class="link small" onclick={() => go('/tx')}>Semua</button></div>
    {#if d.recent.length}
      <div class="list">
        {#each d.recent as t (t.id)}
          <TxItem tx={t} showDate onclick={() => openTx({ tx: t })} />
        {/each}
      </div>
    {:else}
      <div class="card empty">
        <div class="big">✨</div>
        <p>Belum ada transaksi. Coba ketik <strong>“makan siang 25rb”</strong> di atas, atau scan screenshot mutasi bank.</p>
      </div>
    {/if}
  </section>
{/snippet}

{#snippet insightCard(d: Dashboard)}
  {#if app.ai.enabled}
    <section class="card">
      <div class="card-title">
        <span class="row" style="gap:6px"><Icon name="brain" size={16} /> Analisis AI</span>
        <button onclick={genInsight} disabled={insightBusy}>{insight ? 'Perbarui' : 'Buat'}</button>
      </div>
      {#if insightBusy}
        <div class="row muted small"><span class="spinner"></span> Menganalisis keuanganmu…</div>
      {:else if insight}
        <div class="md small">{@html markdown(insight.content)}</div>
        <div class="tiny muted" style="margin-top:8px">Dibuat {insight.created_at.slice(0, 16)} UTC</div>
      {:else}
        <p class="small muted">Dapatkan ringkasan pola belanja dan saran hemat untuk periode ini.</p>
      {/if}
    </section>
  {/if}
{/snippet}

{#snippet accountsCard(d: Dashboard)}
  <section class="card">
    <div class="card-title">Akun <button onclick={() => go('/accounts')}>Kelola</button></div>
    <div class="acclist">
      {#each filled as a (a.id)}
        <button class="accrow" onclick={() => go('/tx', { account: a.id })}>
          <span class="ic">{a.icon}</span><span class="grow ellipsis">{a.name}{#if a.excluded}<span title="Tidak dihitung di total"> 🚫</span>{/if}</span>
          <span class="num bold" class:bad={a.balance < 0}>{rp(a.balance)}</span>
        </button>
      {/each}
      {#if filled.length < accounts.length}
        <button class="accrow muted tiny" onclick={() => go('/accounts')}>{accounts.length - filled.length} akun lain bersaldo Rp0</button>
      {/if}
    </div>
  </section>
{/snippet}

<div class="page wide">
<div class="dash stack">
  <header class="row between head">
    <div class="grow">
      <div class="small muted mob-only">{greeting()}{app.settings.owner_name ? `, ${app.settings.owner_name}` : ''} 👋</div>
      <div class="row pchip">
        <button class="icon-btn sm" onclick={() => d && (periodKey = d.period.prev)} aria-label="Periode sebelumnya"><Icon name="chevron-left" size={18} /></button>
        <button class="ptitle" onclick={() => (periodKey = app.period?.key ?? '')}>
          <span class="bold">{d?.period.label ?? app.period?.label}</span>
          <span class="tiny muted">{d?.period.range ?? app.period?.range}</span>
        </button>
        <button class="icon-btn sm" onclick={() => d && (periodKey = d.period.next)} aria-label="Periode berikutnya"><Icon name="chevron-right" size={18} /></button>
      </div>
    </div>
    <button class="icon-btn filled mob-only" onclick={() => go('/settings')} aria-label="Pengaturan"><Icon name="settings" /></button>
    <div class="quick desk-only">
      <button class="btn sm" onclick={() => openTx({ preset: { type: 'expense' } })}><Icon name="arrow-out" size={16} /> Pengeluaran</button>
      <button class="btn sm" onclick={() => openTx({ preset: { type: 'income' } })}><Icon name="arrow-in" size={16} /> Pemasukan</button>
      <button class="btn sm" onclick={() => openTx({ preset: { type: 'transfer' } })}><Icon name="transfer" size={16} /> Transfer</button>
      <button class="btn sm" onclick={() => fileInput?.click()}><Icon name="camera" size={16} /> Scan mutasi</button>
    </div>
  </header>

  <!-- Bilah AI (disembunyikan bila panel Asisten sudah menyediakan kolom yang sama) -->
  <form class="aibar" class:hidden={dockVisible} onsubmit={submit}>
    <span class="spark"><Icon name="sparkles" size={20} /></span>
    <input
      class="grow"
      bind:value={text}
      placeholder="Catat atau tanya… mis. makan siang 25rb"
      enterkeyhint="send"
      autocomplete="off"
      aria-label="Catat transaksi atau tanya AI"
    />
    <button type="button" class="icon-btn" onclick={() => fileInput?.click()} aria-label="Scan screenshot mutasi"><Icon name="camera" /></button>
    <button type="submit" class="send" aria-label="Kirim"><Icon name="up" size={20} stroke={2.5} /></button>
    <input bind:this={fileInput} type="file" accept="image/*,application/pdf,.pdf" multiple class="hidden" onchange={pickFiles} />
  </form>

  {#if !d && loading}
    <div class="card skeleton" style="height:170px"></div>
    <div class="card skeleton" style="height:90px"></div>
  {:else if d}
    {#if ui.desktop}
      {@render kpis(d)}
      {@render alerts(d)}
      <div class="cols">
        <div class="col main">
          {@render hero(d)}
          {@render dailyCard(d)}
          {@render recentList(d)}
          {@render insightCard(d)}
        </div>
        <div class="col mid">
          {@render billsCard(d)}
          {@render budgetsCard(d)}
        </div>
        <div class="col end">
          {@render accountsCard(d)}
          {@render catsCard(d)}
          {@render sources(d)}
          {@render ahead(d)}
        </div>
      </div>
    {:else}
      {@render hero(d)}
      {@render kpis(d)}
      {@render sources(d)}
      {@render ahead(d)}
      {@render alerts(d)}
      {@render billsCard(d)}
      {@render budgetsCard(d)}
      {@render accountsRow(d)}
      {@render dailyCard(d)}
      {@render recentList(d)}
      {@render insightCard(d)}
    {/if}
  {/if}
</div>
</div>

<style>
  .quick { display: flex; gap: 8px; flex-wrap: wrap; justify-content: flex-end; }
  button.kpi { text-align: left; }

  .fwd { gap: 10px; }
  .fwd > button { width: 100%; text-align: left; }
  .ic { min-width: 22px; white-space: nowrap; text-align: center; flex: none; }
  .top { gap: 10px; }
  .head { align-items: flex-start; }
  .pchip { gap: 0; margin-left: -10px; }
  .icon-btn.sm { width: 32px; height: 36px; }
  .ptitle { display: flex; flex-direction: column; align-items: flex-start; line-height: 1.2; font-size: 20px; }
  .ptitle .bold { font-size: 22px; font-weight: 750; letter-spacing: -0.01em; }
  .aibar {
    display: flex; align-items: center; gap: 4px; padding: 4px 4px 4px 12px; border-radius: 26px;
    background: var(--surface); box-shadow: var(--shadow); border: 1.5px solid transparent;
  }
  .aibar:focus-within { border-color: var(--accent); }
  .aibar input { border: 0; background: transparent; min-height: 44px; font-size: 16px; outline: none; padding: 0 4px; }
  .spark { color: #6250d6; }
  .send { width: 40px; height: 40px; border-radius: 20px; background: var(--accent); color: #fff; display: grid; place-items: center; flex: none; }
  .hero { padding: 18px; display: flex; flex-direction: column; gap: 8px; transition: opacity 0.2s; }
  .hero .big { font-size: 40px; font-weight: 750; letter-spacing: -0.03em; line-height: 1.1; }
  .hero .foot { margin-top: 2px; }
  .weeks { display: grid; grid-template-columns: repeat(4, 1fr); gap: 6px; margin-top: 4px; }
  .wk { background: var(--surface-2); border-radius: 10px; padding: 7px 6px; text-align: center; min-width: 0; }
  .wk .wv { font-weight: 700; font-size: 14px; white-space: nowrap; }
  .wk .tiny { white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
  .wk.cur { background: var(--accent-soft); outline: 1.5px solid var(--accent); }
  .wk.past { opacity: 0.75; }
  .wk.over { background: var(--bad-soft); }
  .cta { text-align: left; }
  .dim { opacity: 0.6; }
  .kpis { display: grid; grid-template-columns: repeat(3, 1fr); gap: 8px; }
  .kpi { padding: 12px; min-width: 0; }
  .kpi .v { font-weight: 700; font-size: 15px; margin: 2px 0; white-space: nowrap; letter-spacing: -0.01em; }
  .alerts { gap: 8px; }
  .alert { display: flex; gap: 10px; align-items: flex-start; padding: 12px 14px; border-radius: 14px; background: var(--surface); box-shadow: var(--shadow); }
  .alert.warn { background: var(--warn-soft); }
  .alert.danger { background: var(--bad-soft); }
  .alert.info { background: var(--accent-soft); }
  .bills { display: flex; flex-direction: column; gap: 10px; }
  .bud { text-align: left; display: flex; flex-direction: column; gap: 6px; width: 100%; }
  .bud .row { gap: 6px; }
  .accs { display: flex; gap: 8px; overflow-x: auto; scrollbar-width: none; margin: 0 -16px; padding: 2px 16px 6px; }
  .accs::-webkit-scrollbar { display: none; }
  .acc { flex: none; min-width: 128px; max-width: 170px; text-align: left; background: var(--surface); border-radius: 14px; padding: 12px; box-shadow: var(--shadow); }
  .acc.total { background: var(--accent); color: #fff; }
  .acc.total .tiny { opacity: 0.85; }
  /* ---- desktop: padat, kolom mengikuti lebar area konten ---- */
  .col { display: flex; flex-direction: column; gap: 12px; min-width: 0; }
  .acclist { display: flex; flex-direction: column; margin: -4px -6px; }
  .accrow { display: flex; align-items: center; gap: 8px; min-height: 30px; padding: 0 6px; border-radius: 8px; text-align: left; }
  .accrow:hover { background: var(--surface-2); }
  @media (min-width: 1024px) {
    .head { align-items: center; }
    .head > .grow { flex: none; }
    .pchip { margin-left: -8px; }
    .icon-btn.sm { width: 28px; height: 32px; }
    .ptitle { flex-direction: row; align-items: baseline; gap: 8px; white-space: nowrap; }
    .ptitle .bold { font-size: 19px; }
    .quick { gap: 6px; flex-wrap: nowrap; }
    .aibar { border-radius: 12px; padding: 2px 3px 2px 12px; }
    .aibar input { min-height: 36px; font-size: 14px; }
    .send { width: 32px; height: 32px; border-radius: 9px; }

    .kpis { grid-template-columns: repeat(4, minmax(0, 1fr)); gap: 12px; }
    .kpi { padding: 10px 14px; }
    .kpi .v { font-size: 19px; line-height: 1.25; margin: 1px 0; }
    button.kpi:hover { background: var(--surface-2); }

    .alerts { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 2px 20px; padding: 8px 14px; border-radius: var(--radius); background: var(--surface); box-shadow: var(--shadow); }
    .alert, .alert.warn, .alert.danger, .alert.info { background: none; box-shadow: none; padding: 2px 0; gap: 8px; border-radius: 0; align-items: center; }
    .alert.danger { color: var(--bad); }
    .alert.warn { color: var(--warn); }
    .more { text-align: left; }

    .cols { display: grid; gap: 12px; align-items: start; grid-template-columns: minmax(0, 1fr); }
    .hero { padding: 12px 14px; gap: 5px; }
    .hero .big { font-size: 28px; }
    .wk { padding: 5px 6px; border-radius: 8px; }
    .bills { gap: 2px; }
    .bill { min-height: 34px; gap: 8px; }
    .bill > .grow { display: flex; align-items: baseline; gap: 8px; }
    .bill > .grow > :last-child { margin-left: auto; white-space: nowrap; }
    .bill .bubble.sm { width: 26px; height: 26px; border-radius: 8px; font-size: 14px; }
    .bill .btn.sm { min-height: 26px; padding: 0 10px; border-radius: 7px; font-size: 12.5px; }
    .bud { gap: 4px; }
    .top, .fwd { gap: 6px; }
    .recent .section-label { margin-top: 2px; }
    /* transaksi terakhir: satu baris per transaksi */
    .recent :global(.list-item .grow) { display: flex; align-items: baseline; gap: 10px; }
    .recent :global(.list-item .desc) { flex: 0 1 auto; max-width: 58%; }
    .recent :global(.list-item .grow > .small) { flex: 1 1 40%; min-width: 0; text-align: right; }
    .recent :global(.list-item) { min-height: 36px; padding-block: 4px; }
    .recent :global(.list-item .amt) { min-width: 92px; text-align: right; }
  }
  @container page (min-width: 700px) {
    .cols { grid-template-columns: minmax(0, 1.45fr) minmax(0, 1fr); grid-template-rows: auto 1fr; }
    .main { grid-row: 1 / span 2; }
  }
  @container page (min-width: 1140px) {
    .cols { grid-template-columns: minmax(0, 1.5fr) minmax(0, 1fr) minmax(0, 1fr); grid-template-rows: auto; }
    .main { grid-row: auto; }
  }
</style>
