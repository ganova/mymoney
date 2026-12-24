import type { AIStatus, Account, Category, Debt, IncomeSource, Ledger, PeriodInfo, Settings, Transaction } from './types';
import { api, setLedger } from './api';

interface Bootstrap {
  settings: Settings;
  accounts: Account[];
  categories: Category[];
  debts: Debt[];
  period: PeriodInfo;
  today: string;
  ai: { enabled: boolean; available: boolean; mode: 'ai' | 'offline'; cli: string; status: AIStatus; model: string; ocr: boolean };
  ledgers: Ledger[];
  ledger_id: number;
  income_sources: IncomeSource[];
  other_accounts: Account[];
  auth_required: boolean;
  version: string;
}

export const app = $state({
  ready: false,
  authRequired: false,
  authenticated: false,
  ledgers: [] as Ledger[],
  ledgerId: 0,
  incomeSources: [] as IncomeSource[],
  /** akun di buku lain, hanya untuk tujuan transfer antar buku */
  otherAccounts: [] as Account[],
  error: '',
  settings: { period_start_day: 28, default_account_id: 0, ai_autosave: false, weekly_allowance: true, ai_mode: 'ai', ai_cli: 'auto', owner_name: '' } as Settings,
  accounts: [] as Account[],
  categories: [] as Category[],
  debts: [] as Debt[],
  period: null as PeriodInfo | null,
  today: '',
  ai: { enabled: false, available: false, mode: 'ai' as 'ai' | 'offline', cli: 'auto', status: { active: '', api_key: false, codex_found: false, claude_found: false } as AIStatus, model: '', ocr: false },
  version: '',
  /** naik setiap kali data berubah, agar halaman memuat ulang */
  dataVersion: 0,
});

export interface ToastState {
  id: number;
  text: string;
  kind: 'ok' | 'error' | 'info';
  action?: { label: string; run: () => void };
}

export const ui = $state({
  toast: null as ToastState | null,
  /** editor transaksi global: tx = edit, preset = baru dengan isian awal */
  txEditor: null as null | { tx?: Transaction; preset?: Partial<Transaction> },
  /** screenshot yang dipilih dari Beranda, diproses di halaman Asisten */
  pendingScan: null as File[] | null,
  /** layar lebar (≥1024px): sidebar, panel Asisten, palet perintah */
  desktop: false,
  /** panel Asisten di sisi kanan (desktop) */
  dock: false,
  /** kalimat dari Beranda/palet yang harus dikirim panel Asisten */
  ask: null as string | null,
  palette: false,
  help: false,
});

// --- mode desktop ---
const mqDesktop = window.matchMedia('(min-width: 1024px)');
function readDock(): boolean {
  try {
    const v = localStorage.getItem('mm_dock');
    if (v !== null) return v === '1';
  } catch {
    /* abaikan */
  }
  return window.innerWidth >= 1360;
}
function syncDesktop() {
  ui.desktop = mqDesktop.matches;
  document.documentElement.classList.toggle('dock-open', ui.desktop && ui.dock);
}
ui.dock = readDock();
syncDesktop();
mqDesktop.addEventListener('change', syncDesktop);

export function setDock(open: boolean): void {
  ui.dock = open;
  try {
    localStorage.setItem('mm_dock', open ? '1' : '0');
  } catch {
    /* abaikan */
  }
  syncDesktop();
}

/** Kirim kalimat ke Asisten: panel kanan di desktop, halaman Asisten di ponsel. */
export function askAssistant(text: string, navigate: (q: string) => void): void {
  if (ui.desktop) {
    if (!ui.dock) setDock(true);
    ui.ask = text;
  } else navigate(text);
}

export async function bootstrap(): Promise<void> {
  try {
    const st = await api.get<{ auth_required: boolean; authenticated: boolean }>('/auth/status');
    app.authRequired = st.auth_required;
    app.authenticated = true;
    await loadBootstrap();
    app.error = '';
  } catch (e) {
    app.error = (e as Error).message;
  } finally {
    app.ready = true;
  }
}

export async function loadBootstrap(): Promise<void> {
  const b = await api.get<Bootstrap>('/bootstrap');
  app.settings = b.settings;
  app.accounts = b.accounts;
  app.categories = b.categories;
  app.debts = b.debts;
  app.period = b.period;
  app.today = b.today;
  app.ai = b.ai;
  app.ledgers = b.ledgers;
  app.ledgerId = b.ledger_id;
  setLedger(b.ledger_id);
  app.incomeSources = b.income_sources;
  app.otherAccounts = b.other_accounts;
  app.authRequired = b.auth_required;
  app.version = b.version;
  app.authenticated = true;
}

/** Panggil setelah ada perubahan data. */
export async function changed(): Promise<void> {
  app.dataVersion++;
  try {
    const [accounts, categories, debts, sources] = await Promise.all([
      api.get<Account[]>('/accounts'),
      api.get<Category[]>('/categories'),
      api.get<Debt[]>('/debts'),
      api.get<IncomeSource[]>('/income-sources'),
    ]);
    app.incomeSources = sources;
    app.accounts = accounts;
    app.categories = categories;
    app.debts = debts;
  } catch {
    /* abaikan; halaman akan menampilkan error sendiri */
  }
}

/** Pindah buku keuangan (Utama/Freelance) lalu muat ulang seluruh data. */
export async function switchLedger(id: number): Promise<void> {
  if (id === app.ledgerId) return;
  setLedger(id);
  try {
    await loadBootstrap();
    app.dataVersion++;
  } catch (e) {
    toastError(e);
  }
}

export function source(id: number | null | undefined): IncomeSource | undefined {
  return id ? app.incomeSources.find((s) => s.id === id) : undefined;
}

/** Akun dari buku mana pun (untuk menampilkan tujuan transfer antar buku). */
export function anyAccount(id: number | null | undefined): Account | undefined {
  return id ? (app.accounts.find((a) => a.id === id) ?? app.otherAccounts.find((a) => a.id === id)) : undefined;
}

export function ledgerName(id: number): string {
  return app.ledgers.find((l) => l.id === id)?.name ?? '';
}

export function acc(id: number | null | undefined): Account | undefined {
  return id ? app.accounts.find((a) => a.id === id) : undefined;
}

/** Total saldo: semua akun aktif, tanpa kartu kredit dan akun yang dikecualikan. */
export function totalBalance(): number {
  return app.accounts.reduce((s, a) => (a.archived || a.excluded || a.type === 'credit' ? s : s + a.balance), 0);
}

/** Pengeluaran/pemasukan yang tidak dihitung: ditandai sendiri atau akunnya dikecualikan. */
export function isExcluded(t: Pick<Transaction, 'type' | 'excluded' | 'account_id'>): boolean {
  return (t.type === 'expense' || t.type === 'income') && (!!t.excluded || !!acc(t.account_id)?.excluded);
}

export function cat(id: number | null | undefined): Category | undefined {
  return id ? app.categories.find((c) => c.id === id) : undefined;
}

export function debt(id: number | null | undefined): Debt | undefined {
  return id ? app.debts.find((d) => d.id === id) : undefined;
}

export function activeAccounts(): Account[] {
  return app.accounts.filter((a) => !a.archived);
}

export function activeCategories(kind?: 'expense' | 'income'): Category[] {
  return app.categories.filter((c) => !c.archived && (!kind || c.kind === kind));
}

let toastTimer: ReturnType<typeof setTimeout> | undefined;
let toastSeq = 0;

export function toast(text: string, opts: { kind?: ToastState['kind']; action?: ToastState['action']; ms?: number } = {}): void {
  clearTimeout(toastTimer);
  ui.toast = { id: ++toastSeq, text, kind: opts.kind ?? 'ok', action: opts.action };
  toastTimer = setTimeout(() => (ui.toast = null), opts.ms ?? (opts.action ? 6000 : 3000));
}

export function toastError(e: unknown): void {
  toast((e as Error)?.message || String(e), { kind: 'error', ms: 5000 });
}

export function openTx(arg: { tx?: Transaction; preset?: Partial<Transaction> } = {}): void {
  ui.txEditor = arg;
}

export function haptic(): void {
  try {
    navigator.vibrate?.(10);
  } catch {
    /* iOS tidak mendukung vibrate; tidak apa-apa */
  }
}
