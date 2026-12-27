<script setup lang="ts">
/** Settings: full settings document editor with collapsible sections. */
import { computed, onMounted, onUnmounted, reactive, ref, watch } from "vue";
import { Events } from "@wailsio/runtime";
import { EV } from "../lib/events";
import * as SettingsSvc from "../../bindings/github.com/neurorift/neurorift/settingsservice.js";
import * as Sys from "../../bindings/github.com/neurorift/neurorift/sysservice.js";
import * as BackupSvc from "../../bindings/github.com/neurorift/neurorift/backupservice.js";
import * as CoreSvc from "../../bindings/github.com/neurorift/neurorift/coreservice.js";
import * as ReportSvc from "../../bindings/github.com/neurorift/neurorift/reportservice.js";
import * as AppSvc from "../../bindings/github.com/neurorift/neurorift/appservice.js";
import * as Geo from "../../bindings/github.com/neurorift/neurorift/geoservice.js";
import * as ProfileSvc from "../../bindings/github.com/neurorift/neurorift/profileservice.js";
import type { Country } from "../../bindings/github.com/neurorift/neurorift/internal/geo/models.js";
import type { PendingInfo, PortableInfo } from "../../bindings/github.com/neurorift/neurorift/models.js";
import type { Settings as SettingsDoc } from "../../bindings/github.com/neurorift/neurorift/internal/settings/models.js";
import {
  store,
  setView,
  checkAppUpdate,
  downloadAppUpdate,
  installAppUpdate,
  openUpdateNotes,
  refreshProxyMode,
  savePACScript,
  setProxyMode,
  setTheme,
  setLayout,
  engineRunning,
  PROXY_MODES,
  type ProxyMode,
  type ThemeMode,
  type LayoutMode,
} from "../store";
import { t, setLang, i18nState, type Lang } from "../lib/i18n";
import { toast, errMsg } from "../lib/toast";
import { askConfirm } from "../lib/confirm";
import { IconChevron, IconFolder, IconWarn, IconCheck, IconEdit, IconRefresh, IconDownload, IconUpload, IconExternal, IconShield, IconTrash, IconPlus } from "../components/Icons";

const form = ref<SettingsDoc | null>(null);
const saving = ref(false);
const autostart = ref(false);

// ---- routing bypass presets (#131): cn / ir / ru ----
const BYPASS = ["cn", "ir", "ru"] as const;

function bypassOn(c: string): boolean {
  return form.value?.routing?.bypass?.includes(c) ?? false;
}

function toggleBypass(c: string): void {
  const f = form.value;
  if (!f) return;
  if (!f.routing) f.routing = { bypass: [], autoFilter: "", autoExcludeFilter: "" } as any;
  if (!f.routing.bypass) f.routing.bypass = [];
  const i = f.routing.bypass.indexOf(c);
  if (i >= 0) f.routing.bypass.splice(i, 1);
  else f.routing.bypass.push(c);
}

async function loadAutostart(): Promise<void> {
  try {
    autostart.value = await Sys.GetAutostart();
  } catch {
    autostart.value = false;
  }
}

async function onAutostart(ev: Event) {
  const target = ev.target as HTMLInputElement;
  const next = target.checked;
  try {
    await Sys.SetAutostart(next);
    autostart.value = next;
    toast.success(next ? t("settings.autostartOn") : t("settings.autostartOff"));
  } catch (e) {
    target.checked = !next;
    toast.error(errMsg(e));
  }
}
loadAutostart();

// ---- portable mode (#18) ----
const portable = ref<PortableInfo | null>(null);
const importing = ref(false);

async function loadPortable(): Promise<void> {
  try {
    portable.value = await AppSvc.PortableInfo();
  } catch {
    portable.value = null;
  }
}
loadPortable();

async function importLegacy(): Promise<void> {
  if (importing.value) return;
  importing.value = true;
  try {
    portable.value = await AppSvc.PortableImportLegacy();
    toast.success(t("settings.portable.imported"));
  } catch (e) {
    toast.error(`${t("settings.portable.importFailed")}: ${errMsg(e)}`);
  } finally {
    importing.value = false;
  }
}

// ---- proxy chains (#107): created from node chips on the Dashboard;
// this card lists them and allows removal. Removal goes through the
// service (read-modify-write + engine reapply) and syncs the local form
// so a later Save cannot resurrect the deleted chain.
const chainBusy = ref(false);

async function removeChain(id: string): Promise<void> {
  if (chainBusy.value) return;
  chainBusy.value = true;
  try {
    const next = await SettingsSvc.RemoveProxyChain(id);
    if (form.value) form.value.proxyChains = next ?? [];
    toast.success(t("dash.chainRemoved"));
  } catch (e) {
    toast.error(errMsg(e));
  } finally {
    chainBusy.value = false;
  }
}

// ---- rule scripts (#17): tiny JS snippets compiled to mihomo rule lines.
// The editor validates (PreviewRuleScript) before saving; the backend
// compiles again on save and refuses anything that does not emit valid
// rules. Scripts render below the routing overrides, above the catch-all.
const scriptBusy = ref(false);
const scriptEditing = ref(false);
const scriptDraft = ref({ id: "", name: "", source: "", enabled: true });
const scriptPreview = ref<string[]>([]);
const scriptError = ref("");

const SCRIPT_EXAMPLE = `// emit rules: return a string or an array of strings
return [
  domainSuffix("openai.com", "PROXY"),
  and([network("udp"), dstPort(53)], "DIRECT"),
];`;

function newScript(): void {
  scriptDraft.value = { id: "", name: "", source: SCRIPT_EXAMPLE, enabled: true };
  scriptPreview.value = [];
  scriptError.value = "";
  scriptEditing.value = true;
}

function editScript(sc: { id: string; name: string; source: string; enabled: boolean }): void {
  scriptDraft.value = { id: sc.id, name: sc.name, source: sc.source, enabled: sc.enabled };
  scriptPreview.value = [];
  scriptError.value = "";
  scriptEditing.value = true;
}

async function validateScript(): Promise<void> {
  scriptError.value = "";
  scriptPreview.value = [];
  scriptBusy.value = true;
  try {
    const rules = await SettingsSvc.PreviewRuleScript(scriptDraft.value.source);
    scriptPreview.value = rules ?? [];
    toast.success(t("settings.scriptsValidatedToast"));
  } catch (e) {
    scriptError.value = errMsg(e);
  } finally {
    scriptBusy.value = false;
  }
}

async function saveRuleScript(): Promise<void> {
  if (scriptBusy.value) return;
  scriptBusy.value = true;
  try {
    const next = await SettingsSvc.SaveRuleScript({
      id: scriptDraft.value.id,
      name: scriptDraft.value.name,
      enabled: scriptDraft.value.enabled,
      source: scriptDraft.value.source,
      preview: [],
    });
    if (form.value) form.value.ruleScripts = next ?? [];
    scriptEditing.value = false;
    toast.success(t("settings.scriptsSavedToast"));
  } catch (e) {
    toast.error(errMsg(e));
  } finally {
    scriptBusy.value = false;
  }
}

async function toggleRuleScript(sc: { id: string; name: string; source: string; enabled: boolean; preview?: string[] }): Promise<void> {
  if (scriptBusy.value) return;
  scriptBusy.value = true;
  try {
    const next = await SettingsSvc.SaveRuleScript({
      id: sc.id, name: sc.name, source: sc.source, enabled: !sc.enabled, preview: sc.preview ?? [],
    });
    if (form.value) form.value.ruleScripts = next ?? [];
  } catch (e) {
    toast.error(errMsg(e));
  } finally {
    scriptBusy.value = false;
  }
}

async function removeRuleScript(id: string): Promise<void> {
  if (scriptBusy.value) return;
  if (!(await askConfirm({ title: t("settings.scriptsDeleteConfirm"), danger: true }))) return;
  scriptBusy.value = true;
  try {
    const next = await SettingsSvc.DeleteRuleScript(id);
    if (form.value) form.value.ruleScripts = next ?? [];
    toast.success(t("settings.scriptsDeletedToast"));
  } catch (e) {
    toast.error(errMsg(e));
  } finally {
    scriptBusy.value = false;
  }
}

const open = reactive<Record<string, boolean>>({
  general: true,
  proxy: false,
  ports: false,
  testing: false,
  failover: false,
  core: false,
  geo: false,
  dns: false,
  nodes: false,
  sniffer: false,
  tun: false,
  subscriptions: false,
  routing: false,
  scripts: false,
  chains: false,
  maintenance: false,
  updates: false,
  reporting: false,
  schedule: false,
  integration: false,
  enhance: false,
});

/* ---------------------------------------------------------------- */
/* Geo databases (#106) + maintenance (#103/#105)                      */
/* ---------------------------------------------------------------- */

const GEO_MIRRORS = ["", "jsdelivr", "fastly", "ghproxy", "direct"] as const;

const geoBusy = ref(false);

/** Update geo now: persist the mirror choice, then delete + refetch. */
async function updateGeoNow(): Promise<void> {
  if (geoBusy.value) return;
  geoBusy.value = true;
  try {
    await save(); // persist the mirror selection first
    await CoreSvc.RefreshGeoData();
    toast.success(t("settings.geoUpdated"));
  } catch (e) {
    toast.error(errMsg(e));
  } finally {
    geoBusy.value = false;
  }
}

const uwpBusy = ref(false);

/** UWP loopback exemption (#105): one UAC prompt via the elevated child. */
async function exemptUWP(): Promise<void> {
  if (uwpBusy.value) return;
  uwpBusy.value = true;
  try {
    const res = await Sys.ExemptUWP();
    if (res.elevated) toast.success(t("settings.uwpDone", { n: res.families }));
    else toast.success(t("settings.uwpPrompted"));
  } catch (e) {
    toast.error(errMsg(e));
  } finally {
    uwpBusy.value = false;
  }
}

const backupBusy = ref(false);

/** Export the full app state as a zip (#103). */
async function exportBackup(): Promise<void> {
  if (backupBusy.value) return;
  backupBusy.value = true;
  try {
    const sum = await Sys.BackupExport();
    if (sum) toast.success(t("settings.backupDone", { n: sum.files }));
  } catch (e) {
    toast.error(errMsg(e));
  } finally {
    backupBusy.value = false;
  }
}

const restoreBusy = ref(false);

/** Restore state from a backup zip, then relaunch (#103). */
async function restoreBackup(): Promise<void> {
  if (restoreBusy.value) return;
  const ok = await askConfirm({
    title: t("settings.backupRestoreTitle"),
    body: t("settings.backupRestoreWarn"),
    danger: true,
    confirmLabel: t("common.confirm"),
  });
  if (!ok) return;
  restoreBusy.value = true;
  try {
    const sum = await Sys.BackupRestore();
    if (sum) {
      toast.success(t("settings.backupRestored", { n: sum.files }));
      await Sys.RestartApp();
    }
  } catch (e) {
    toast.error(errMsg(e));
  } finally {
    restoreBusy.value = false;
  }
}

// ---- one-file backup & restore (#132, Throne parity) ----
const nrExportBusy = ref(false);
const nrImportBusy = ref(false);

/** Export the one-file .nrbackup document into the managed backups dir (#132). */
async function exportNrBackup(): Promise<void> {
  if (nrExportBusy.value) return;
  nrExportBusy.value = true;
  try {
    const res = await BackupSvc.ExportBackup();
    if (res) toast.success(t("settings.nrbackupExported", { path: res.path }));
  } catch (e) {
    toast.error(errMsg(e));
  } finally {
    nrExportBusy.value = false;
  }
}

/** Import a .nrbackup document — full replace, applied in place, no restart (#132). */
async function importNrBackup(): Promise<void> {
  if (nrImportBusy.value) return;
  const ok = await askConfirm({
    title: t("settings.nrbackupImportTitle"),
    body: t("settings.nrbackupImportWarn"),
    danger: true,
    confirmLabel: t("common.confirm"),
  });
  if (!ok) return;
  nrImportBusy.value = true;
  try {
    const report = await BackupSvc.ImportBackup();
    if (report) {
      toast.success(t("settings.nrbackupImported", { n: report.profiles }));
      if (report.skipped?.length) {
        toast.info(t("settings.nrbackupSkipped", { n: report.skipped.length }));
      }
    }
  } catch (e) {
    toast.error(errMsg(e));
  } finally {
    nrImportBusy.value = false;
  }
}

/** Reveal the managed backups directory (#132). */
async function openBackupsFolder(): Promise<void> {
  try {
    await BackupSvc.OpenBackupsFolder();
  } catch (e) {
    toast.error(errMsg(e));
  }
}

// ---- TUN service mode (#14) ----
// Service state lives in the store (bootstrap + settings:changed refresh);
// Settings keeps the action buttons and the post-action result polling.
const tunSvc = computed(() => store.tunService);
const serviceRunning = computed(() => !!store.tunService?.running);

// --- Proxy mode (#15) ------------------------------------------------
const currentMode = computed<ProxyMode>(() => {
  const m = store.proxyMode?.mode ?? "";
  return m === "system" || m === "pac" ? m : "off";
});
const pacUrl = computed(() => store.proxyMode?.pacUrl ?? "");
const pacScript = ref("");
const pacScriptDirty = ref(false);

async function loadPacScript(): Promise<void> {
  try {
    pacScript.value = await Sys.GetPACScript();
    pacScriptDirty.value = false;
  } catch {
    /* non-fatal — the card still works with the default script */
  }
}

async function applyMode(m: ProxyMode): Promise<void> {
  await setProxyMode(m);
}

async function saveScript(): Promise<void> {
  await savePACScript(pacScript.value);
  pacScriptDirty.value = false;
}

async function resetScript(): Promise<void> {
  await savePACScript("");
  pacScript.value = await Sys.GetPACScript();
  pacScriptDirty.value = false;
}

function markPacDirty(): void {
  pacScriptDirty.value = true;
}

const tunSvcBusy = ref(false);
let tunSvcPoll: ReturnType<typeof setInterval> | null = null;

async function refreshTunService(): Promise<void> {
  try {
    store.tunService = await Sys.TunServiceStatus();
  } catch {
    store.tunService = null;
  }
}
void refreshTunService();

// Poll for a bounded window after install/uninstall: the action runs in a
// detached elevated child, so the result arrives asynchronously.
function pollTunService(seconds: number): void {
  if (tunSvcPoll) clearInterval(tunSvcPoll);
  let left = seconds;
  tunSvcPoll = setInterval(() => {
    left -= 1;
    void refreshTunService();
    if (left <= 0 && tunSvcPoll) {
      clearInterval(tunSvcPoll);
      tunSvcPoll = null;
    }
  }, 1000);
}

async function installTunService(): Promise<void> {
  if (tunSvcBusy.value) return;
  tunSvcBusy.value = true;
  try {
    await Sys.TunServiceInstall();
    toast.info(t("settings.tunService.installRequested"));
    pollTunService(20);
  } catch (e) {
    toast.error(`${t("settings.tunService.installFailed")}: ${errMsg(e)}`);
  } finally {
    tunSvcBusy.value = false;
    void refreshTunService();
  }
}

async function uninstallTunService(): Promise<void> {
  if (tunSvcBusy.value) return;
  tunSvcBusy.value = true;
  try {
    await Sys.TunServiceUninstall();
    toast.info(t("settings.tunService.uninstallRequested"));
    pollTunService(20);
  } catch (e) {
    toast.error(`${t("settings.tunService.uninstallFailed")}: ${errMsg(e)}`);
  } finally {
    tunSvcBusy.value = false;
    void refreshTunService();
  }
}

const SECTIONS = [
  { id: "general", label: "settings.secGeneral" },
  { id: "ports", label: "settings.secPorts" },
  { id: "testing", label: "settings.secTesting" },
  { id: "failover", label: "settings.secFailover" },
  { id: "core", label: "settings.secCore" },
  { id: "dns", label: "settings.secDns" },
  { id: "nodes", label: "settings.secNodes" },
  { id: "sniffer", label: "settings.secSniffer" },
  { id: "tun", label: "settings.secTun" },
  { id: "subscriptions", label: "settings.secSubscriptions" },
  { id: "routing", label: "settings.secRouting" },
  { id: "schedule", label: "settings.secSchedule" },
  { id: "integration", label: "settings.secIntegration" },
  { id: "enhance", label: "settings.secEnhance" },
  { id: "updates", label: "settings.secUpdates" },
  { id: "reporting", label: "settings.secReporting" },
] as const;

const upd = computed(() => store.appUpdate);
const updBusy = computed(
  () => upd.value?.state === "checking" || upd.value?.state === "downloading" || upd.value?.state === "restarting",
);

// ---- problem reporting (#36) ----
const pending = ref<PendingInfo[]>([]);
const reportBusy = ref(false);

async function loadPending(): Promise<void> {
  try {
    pending.value = (await ReportSvc.Pending()) ?? [];
  } catch {
    pending.value = [];
  }
}

function toggleReporting(openIt: boolean): void {
  open.reporting = openIt;
  if (openIt) loadPending();
}

async function sendTestReport(): Promise<void> {
  if (reportBusy.value) return;
  reportBusy.value = true;
  try {
    await ReportSvc.SendTestReport();
    toast.success(t("reporting.sentToast"));
  } catch (e) {
    toast.error(`${t("reporting.failed")}: ${errMsg(e)}`);
  } finally {
    reportBusy.value = false;
    loadPending();
  }
}

async function sendOne(id: string): Promise<void> {
  if (reportBusy.value) return;
  reportBusy.value = true;
  try {
    await ReportSvc.Send(id);
    toast.success(t("reporting.sentToast"));
  } catch (e) {
    toast.error(`${t("reporting.failed")}: ${errMsg(e)}`);
  } finally {
    reportBusy.value = false;
    loadPending();
  }
}

async function sendAllReports(): Promise<void> {
  if (reportBusy.value) return;
  reportBusy.value = true;
  try {
    const n = await ReportSvc.SendAll();
    toast.success(t("reporting.sentCountToast", { n }));
  } catch (e) {
    toast.error(`${t("reporting.failed")}: ${errMsg(e)}`);
  } finally {
    reportBusy.value = false;
    loadPending();
  }
}

async function deleteOne(id: string): Promise<void> {
  try {
    await ReportSvc.Delete(id);
    toast.info(t("reporting.deleteToast"));
  } catch (e) {
    toast.error(errMsg(e));
  } finally {
    loadPending();
  }
}

async function openReportsFolder(): Promise<void> {
  try {
    await ReportSvc.OpenFolder();
  } catch (e) {
    toast.error(errMsg(e));
  }
}

const tokenHelpURL = "https://github.com/settings/personal-access-tokens/new";

// Live-refresh the pending list while the settings view is mounted (#36).
let offReports: (() => void) | undefined;
onMounted(() => {
  offReports = Events.On(EV.reportsChanged, () => loadPending()) as unknown as () => void;
});

// PAC mode (#15): load the script editor + the current mode snapshot.
onMounted(() => {
  void loadPacScript();
  void refreshProxyMode();
});
onUnmounted(() => {
  offReports?.();
  if (tunSvcPoll) clearInterval(tunSvcPoll);
});

function clone<T>(v: T): T {
  return JSON.parse(JSON.stringify(v)) as T;
}

watch(
  () => store.settings,
  (s) => {
    if (!s) return;
    if (!form.value || !isDirty()) form.value = clone(s);
  },
  { immediate: true, deep: false },
);

const dirty = computed(() => !!form.value && !!store.settings && JSON.stringify(form.value) !== JSON.stringify(store.settings));

function isDirty(): boolean {
  return !!form.value && !!store.settings && JSON.stringify(form.value) !== JSON.stringify(store.settings);
}

const dnsText = computed<string>({
  get: () => (form.value?.dns?.nameservers ?? []).join("\n"),
  set: (v: string) => {
    if (!form.value) return;
    form.value.dns.nameservers = v
      .split("\n")
      .map((s) => s.trim())
      .filter(Boolean);
  },
});

// ---- system-proxy bypass list (#218) ----
// Windows ProxyOverride syntax, one entry per line. The backend sanitizes
// (trim/dedupe/cap) on save and re-applies the list to the registry while
// our system proxy is enabled, so edits land without a restart.
const bypassText = computed<string>({
  get: () => (form.value?.bypassDomains ?? []).join("\n"),
  set: (v: string) => {
    if (!form.value) return;
    form.value.bypassDomains = v
      .split(/\r?\n/)
      .map((s) => s.trim())
      .filter(Boolean);
  },
});
const bypassRestoring = ref(false);
async function restoreBypassDefaults(): Promise<void> {
  if (bypassRestoring.value) return;
  bypassRestoring.value = true;
  try {
    const defaults = await SettingsSvc.DefaultBypassDomains();
    if (form.value) form.value.bypassDomains = defaults ?? [];
    toast.success(t("settings.bypassRestored"));
  } catch (e) {
    toast.error(errMsg(e));
  } finally {
    bypassRestoring.value = false;
  }
}

// ---- connection defaults (#96) ----
// The KCP section acts as defaults for vmess kcp-transport nodes; the
// backend only emits the override when the section deviates from the
// factory values. The checkbox mirrors that state; toggling it off restores
// the factory values before save so the config stays untouched.
const KCP_FACTORY = {
  mtu: 1350,
  tti: 50,
  uplinkCapacity: 5,
  downlinkCapacity: 20,
  congestion: false,
  writeBufferMb: 2,
  readBufferMb: 2,
  seed: "",
};
const kcpTouched = ref(false);
watch(
  () => form.value?.kcp,
  (k) => {
    kcpTouched.value = !!k && JSON.stringify(k) !== JSON.stringify(KCP_FACTORY);
  },
  { immediate: true },
);

function onLanguage(e: Event): void {
  const lang = (e.target as HTMLSelectElement).value as Lang;
  if (!form.value) return;
  form.value.language = lang;
  setLang(lang); // instant feedback; persisted with Save
}

// ---- web dashboard (#219) ----
// The core itself serves the selected dashboard at /ui/ on the controller
// port; the zip is downloaded by the core on first start (mirror-aware —
// the baked URL honors the gh-proxy prefix). The URL params pre-fill the
// dashboard's login (host/port/secret) so the user doesn't have to dig the
// secret out of the settings file; the URL stays on this machine.
const dashboardURL = computed<string>(() => {
  const port = form.value?.ports?.controller ?? 0;
  const secret = form.value?.controllerSecret ?? "";
  const params = new URLSearchParams({ hostname: "127.0.0.1", port: String(port) });
  if (secret) params.set("secret", secret);
  return `http://127.0.0.1:${port}/ui/?${params.toString()}`;
});
async function openDashboard(): Promise<void> {
  try {
    await Sys.OpenURL(dashboardURL.value);
  } catch (e) {
    toast.error(errMsg(e));
  }
}

async function save(): Promise<void> {
  if (!form.value || saving.value) return;
  if (!kcpTouched.value) {
    form.value.kcp = { ...KCP_FACTORY } as SettingsDoc["kcp"];
  }
  saving.value = true;
  try {
    const saved = await SettingsSvc.Save(clone(form.value));
    store.settings = saved;
    toast.success(t("settings.saved"));
  } catch (e) {
    toast.error(`${t("settings.saveFailed")}: ${errMsg(e)}`);
  } finally {
    saving.value = false;
  }
}

function reset(): void {
  if (store.settings) form.value = clone(store.settings);
}

async function openFolder(which: "config" | "core" | "logs"): Promise<void> {
  try {
    await Sys.OpenFolder(which);
  } catch (e) {
    toast.error(errMsg(e));
  }
}

// ---- factory reset (owner order 2026-12-21) ----
const resetting = ref(false);
async function factoryReset(): Promise<void> {
  const ok = await askConfirm({
    title: t("settings.resetConfirmTitle"),
    body: t("settings.resetConfirmBody"),
    confirmLabel: t("settings.resetConfirmBtn"),
    danger: true,
  });
  if (!ok) return;
  resetting.value = true;
  try {
    await Sys.FactoryReset();
    toast.success(t("settings.resetDone"));
    // Every store/section state is stale after the wipe; a full reload
    // re-reads settings, profiles and engine status from the services.
    setTimeout(() => window.location.reload(), 600);
  } catch (e) {
    toast.error(errMsg(e));
    resetting.value = false;
  }
}

/* ---------------------------------------------------------------- */
/* routing overrides (#50 / #10)                                      */
/* ---------------------------------------------------------------- */

const OV_TYPES = ["domain-suffix", "domain", "domain-keyword", "process-name", "ip-cidr", "geoip"] as const;

/** Route targets offered as suggestions: built-ins + groups + their nodes. */
const targetOptions = computed<string[]>(() => {
  const opts = ["DIRECT", "REJECT"];
  for (const g of store.groups) {
    if (!g.hidden) opts.push(g.name);
    for (const n of g.all) opts.push(n.name);
  }
  return [...new Set(opts)];
});

function addOverride(): void {
  if (!form.value) return;
  form.value.routingOverrides = [
    ...(form.value.routingOverrides ?? []),
    { pattern: "", type: "domain-suffix", target: "DIRECT" },
  ];
}

function removeOverride(i: number): void {
  form.value?.routingOverrides?.splice(i, 1);
}

// ---- rule providers (#115) ----
function addRuleProvider(): void {
  if (!form.value) return;
  form.value.ruleProviders = [
    ...(form.value.ruleProviders ?? []),
    { name: "", behavior: "domain", format: "yaml", url: "", intervalH: 24, target: "", viaProxy: false } as any,
  ];
}
function removeRuleProvider(i: number): void {
  form.value?.ruleProviders?.splice(i, 1);
}

// ---- custom proxy-groups (#198) ----
function addCustomGroup(): void {
  if (!form.value) return;
  form.value.customGroups = [
    ...(form.value.customGroups ?? []),
    {
      name: "",
      type: "select",
      filter: "",
      excludeFilter: "",
      excludeType: "",
      url: "",
      intervalSec: 0,
      tolerance: 0,
      strategy: "",
      includeDirect: false,
      hidden: false,
      enabled: true,
    } as any,
  ];
}
function removeCustomGroup(i: number): void {
  form.value?.customGroups?.splice(i, 1);
}

// ---- custom inbound listeners (#212) ----
function addListener(): void {
  if (!form.value) return;
  form.value.listeners = [
    ...(form.value.listeners ?? []),
    { kind: "mixed", port: 25000, listen: "127.0.0.1", udp: true, enabled: true, users: [] } as any,
  ];
}
function removeListener(i: number): void {
  form.value?.listeners?.splice(i, 1);
}
function addListenerUser(l: any): void {
  l.users = [...(l.users ?? []), { username: "", password: "" }];
}
function removeListenerUser(l: any, j: number): void {
  l.users?.splice(j, 1);
}
// listenerOpenRelay mirrors the #155 warning: a 0.0.0.0 listener with no
// per-listener users and no global authentication block accepts the whole
// LAN (and anything that can reach the interface) without credentials.
function listenerOpenRelay(l: any): boolean {
  return !!(
    l.enabled &&
    l.listen === "0.0.0.0" &&
    !l.users?.length &&
    !form.value?.lan?.authentication?.length
  );
}

// ---- schedule (#119) ----
const DAYS = ["Su", "Mo", "Tu", "We", "Th", "Fr", "Sa"];
function addScheduleRule(): void {
  if (!form.value) return;
  form.value.schedule = [
    ...(form.value.schedule ?? []),
    {
      id: "sch-" + Date.now().toString(36),
      name: "",
      enabled: true,
      windows: [{ days: [0, 1, 2, 3, 4, 5, 6], from: "18:00", to: "23:59" }],
      action: "set-mode",
      mode: "rule",
      profileId: "",
    } as any,
  ];
}
function removeScheduleRule(i: number): void {
  form.value?.schedule?.splice(i, 1);
}
function addScheduleWindow(r: any): void {
  r.windows = [...(r.windows ?? []), { days: [0, 1, 2, 3, 4, 5, 6], from: "09:00", to: "17:00" }];
}
function removeScheduleWindow(r: any, i: number): void {
  r.windows?.splice(i, 1);
}
function toggleScheduleDay(r: any, winIdx: number, d: number): void {
  const w = r.windows?.[winIdx];
  if (!w?.days) return;
  const i = w.days.indexOf(d);
  if (i >= 0) w.days.splice(i, 1);
  else w.days.push(d);
}

// ---- text list helpers (one entry per line) ----
function evLines(e: Event): string {
  return (e.target as HTMLTextAreaElement).value;
}

function linesOf(v: string[] | undefined): string {
  return (v ?? []).join("\n");
}
function setLines(v: string): string[] {
  return v
    .split("\n")
    .map((x) => x.trim())
    .filter((x) => x.length > 0);
}
function mapText(m: Record<string, string | undefined> | undefined): string {
  return Object.entries(m ?? {})
    .filter(([k, v]) => k !== "" && v !== undefined)
    .map(([k, v]) => k + ": " + v)
    .join("\n");
}
function setMapText(v: string): Record<string, string> {
  const out: Record<string, string> = {};
  for (const line of v.split("\n")) {
    const t2 = line.trim();
    if (!t2) continue;
    const i = t2.indexOf(":");
    if (i <= 0) continue;
    const k = t2.slice(0, i).trim();
    const val = t2.slice(i + 1).trim();
    if (k && val) out[k] = val;
  }
  return out;
}

// ---- enhancement chain (#114) ----
const enhanceProfileId = ref("");
const enhanceDoc = ref("");
const enhanceBusy = ref(false);
function loadEnhance(): void {
  const p = store.profiles.find((x: any) => x.id === enhanceProfileId.value);
  enhanceDoc.value = p?.enhance ?? "";
}
const enhancePlaceholder = `prepend-rules:
  - DOMAIN-SUFFIX,example.com,DIRECT
append-proxy-groups:
  - name: My Group
    type: select
    proxies: [DIRECT]
dns:
  enhanced-mode: redir-host`;

async function saveEnhance(): Promise<void> {
  if (!enhanceProfileId.value) return;
  enhanceBusy.value = true;
  try {
    await ProfileSvc.SetEnhance(enhanceProfileId.value, enhanceDoc.value);
    toast.info(t("settings.enhanceSaved"));
  } catch (e) {
    toast.error(`${t("settings.enhanceSaveFailed")}: ${errMsg(e)}`);
  } finally {
    enhanceBusy.value = false;
  }
}

function moveOverride(i: number, dir: -1 | 1): void {
  const arr = form.value?.routingOverrides;
  if (!arr) return;
  const j = i + dir;
  if (j < 0 || j >= arr.length) return;
  [arr[i], arr[j]] = [arr[j], arr[i]];
}

/** Exports the override list as the YAML snippet the importer reads. */
function exportOverrides(): void {
  const list = form.value?.routingOverrides ?? [];
  if (!list.length) return;
  const lines = list.map(
    (o) => `  - pattern: ${JSON.stringify(o.pattern)}\n    type: ${o.type}\n    target: ${JSON.stringify(o.target)}`,
  );
  const text = `routingOverrides:\n${lines.join("\n")}\n`;
  const blob = new Blob([text], { type: "text/yaml" });
  const a = document.createElement("a");
  a.href = URL.createObjectURL(blob);
  a.download = "neurorift-overrides.yaml";
  a.click();
  URL.revokeObjectURL(a.href);
}

const ovFile = ref<HTMLInputElement | null>(null);

/** Parses our strict snippet format (see exportOverrides). */
function parseOverridesYAML(text: string): { pattern: string; type: string; target: string }[] {
  const strip = (v: string): string => {
    v = v.trim();
    if (v.length >= 2 && ((v.startsWith('"') && v.endsWith('"')) || (v.startsWith("'") && v.endsWith("'")))) {
      return v.slice(1, -1);
    }
    return v;
  };
  const out: { pattern: string; type: string; target: string }[] = [];
  let cur: { pattern: string; type: string; target: string } | null = null;
  const push = () => {
    if (cur && cur.pattern && cur.target) out.push(cur);
    cur = null;
  };
  for (const line of text.split(/\r?\n/)) {
    let m = line.match(/^\s*-\s*pattern:\s*(.+)$/);
    if (m) {
      push();
      cur = { pattern: strip(m[1]), type: "domain-suffix", target: "" };
      continue;
    }
    m = line.match(/^\s*type:\s*(\S+)\s*$/);
    if (m && cur) {
      cur.type = (OV_TYPES as readonly string[]).includes(m[1]) ? m[1] : "domain-suffix";
      continue;
    }
    m = line.match(/^\s*target:\s*(.+)$/);
    if (m && cur) {
      cur.target = strip(m[1]);
    }
  }
  push();
  return out;
}

async function importOverrides(ev: Event): Promise<void> {
  const input = ev.target as HTMLInputElement;
  const file = input.files?.[0];
  input.value = "";
  if (!file || !form.value) return;
  try {
    const text = await file.text();
    const parsed = parseOverridesYAML(text);
    if (!parsed.length) throw new Error("no entries");
    form.value.routingOverrides = [...(form.value.routingOverrides ?? []), ...parsed];
    toast.success(t("settings.routingImported", { n: parsed.length }));
  } catch {
    toast.error(t("settings.routingImportFailed"));
  }
}

/* ---------------------------------------------------------------- */
/* country routing (#122): geo database country picker              */
/* ---------------------------------------------------------------- */

const geoCountries = ref<Country[]>([]);
const countrySearch = ref("");
/** The routing target newly tapped countries get assigned to. */
const countryTarget = ref("DIRECT");

onMounted(() => {
  void Geo.Countries()
    .then((list: any) => {
      geoCountries.value = list ?? [];
    })
    .catch(() => {
      geoCountries.value = [];
    });
});

/** All geoip-type overrides as code -> target (the picker's storage). */
const countryAssignments = computed<Map<string, string>>(() => {
  const m = new Map<string, string>();
  for (const o of form.value?.routingOverrides ?? []) {
    if (o.type === "geoip") m.set(o.pattern.trim().toUpperCase(), o.target);
  }
  return m;
});

function countryName(c: Country): string {
  return i18nState.lang === "fa" ? c.nameFa : c.nameEn;
}

const filteredCountries = computed<Country[]>(() => {
  const q = countrySearch.value.trim().toLowerCase();
  if (!q) return geoCountries.value;
  return geoCountries.value.filter(
    (c) =>
      c.code.toLowerCase().includes(q) ||
      c.nameEn.toLowerCase().includes(q) ||
      c.nameFa.includes(countrySearch.value.trim()),
  );
});

/** Tap semantics: same target removes, different target overwrites, none assigns. */
function toggleCountry(code: string): void {
  const arr = form.value?.routingOverrides;
  if (!arr) return;
  const idx = arr.findIndex(
    (o) => o.type === "geoip" && o.pattern.trim().toUpperCase() === code,
  );
  if (idx >= 0) {
    if (arr[idx].target === countryTarget.value) {
      arr.splice(idx, 1);
    } else {
      arr[idx].target = countryTarget.value;
    }
    return;
  }
  arr.push({ pattern: code, type: "geoip", target: countryTarget.value });
}

function removeCountry(code: string): void {
  const arr = form.value?.routingOverrides;
  if (!arr) return;
  const idx = arr.findIndex(
    (o) => o.type === "geoip" && o.pattern.trim().toUpperCase() === code,
  );
  if (idx >= 0) arr.splice(idx, 1);
}

/** Compact target label for the chip badge / assigned list. */
function shortTarget(target: string | undefined): string {
  if (!target) return "";
  if (target === "DIRECT" || target === "REJECT") return target;
  return target.length > 16 ? `${target.slice(0, 15)}…` : target;
}

/* ---------------------------------------------------------------- */
/* appearance & layout (#123 Stitch design): persisted instantly     */
/* via the store actions (shell applies live), then mirrored into   */
/* the local form so a later whole-document Save cannot revert it.   */
/* ---------------------------------------------------------------- */

async function setUiTheme(theme: ThemeMode): Promise<void> {
  if (!form.value) return;
  await setTheme(theme);
  if (store.settings && form.value) form.value.ui = JSON.parse(JSON.stringify(store.settings.ui));
}

async function setUiLayout(layout: LayoutMode): Promise<void> {
  if (!form.value) return;
  await setLayout(layout);
  if (store.settings && form.value) form.value.ui = JSON.parse(JSON.stringify(store.settings.ui));
}
</script>

<template>
  <div class="view">
    <div v-if="!form" class="panel">
      <div class="empty">
        <span class="spinner lg" />
        <div class="e-body">{{ t("common.loading") }}</div>
      </div>
    </div>

    <template v-else>
      <!-- Appearance & layout (#123 Stitch design): window layout + theme -->
      <section class="panel">
        <div class="row" style="justify-content: space-between; flex-wrap: wrap; gap: 12px">
          <div class="row" style="gap: 10px; flex-wrap: wrap">
            <span class="label-md">{{ t("settings.windowLayout") }}</span>
            <div class="seg" role="group" :aria-label="t('settings.windowLayout')">
              <button
                :class="{ active: (form.ui?.layout ?? 'compact') !== 'desktop' }"
                :aria-pressed="(form.ui?.layout ?? 'compact') !== 'desktop'"
                @click="setUiLayout('compact')"
              >
                {{ t("settings.layoutCompact") }}
              </button>
              <button
                :class="{ active: form.ui?.layout === 'desktop' }"
                :aria-pressed="form.ui?.layout === 'desktop'"
                @click="setUiLayout('desktop')"
              >
                {{ t("settings.layoutDesktop") }}
              </button>
            </div>
          </div>
          <div class="row" style="gap: 10px; flex-wrap: wrap">
            <span class="label-md">{{ t("settings.theme") }}</span>
            <div class="seg" role="group" :aria-label="t('settings.theme')">
              <button
                :class="{ active: form.ui?.theme === 'light' }"
                :aria-pressed="form.ui?.theme === 'light'"
                @click="setUiTheme('light')"
              >
                {{ t("settings.themeLight") }}
              </button>
              <button
                :class="{ active: (form.ui?.theme ?? 'dark') === 'dark' }"
                :aria-pressed="(form.ui?.theme ?? 'dark') === 'dark'"
                @click="setUiTheme('dark')"
              >
                {{ t("settings.themeDark") }}
              </button>
              <button
                :class="{ active: form.ui?.theme === 'system' }"
                :aria-pressed="form.ui?.theme === 'system'"
                @click="setUiTheme('system')"
              >
                {{ t("settings.themeSystem") }}
              </button>
            </div>
          </div>
          <button class="btn sm" @click="setView('about')">{{ t("nav.about") }}</button>
        </div>
      </section>

      <div class="panel">
        <div class="row" style="justify-content: space-between">
          <span v-if="dirty" class="badge warn">{{ t("common.save") }}?</span>
          <span v-else class="badge success"><IconCheck :size="11" /> {{ t("settings.saved") }}</span>
          <div class="row">
            <button class="btn" :disabled="!dirty || saving" @click="reset()">{{ t("common.reset") }}</button>
            <button class="btn primary" :disabled="!dirty || saving" @click="save()">
              <span v-if="saving" class="spinner" style="border-top-color: var(--accent)" />
              {{ t("common.save") }}
            </button>
          </div>
        </div>
      </div>

      <!-- General -->
      <section class="panel">
        <button class="section-head" :aria-expanded="open.general" @click="open.general = !open.general">
          <IconChevron :size="14" class="chev" :class="{ open: open.general }" />
          {{ t("settings.secGeneral") }}
        </button>
        <div v-if="open.general" class="form-grid" style="margin-top: 12px">
          <div class="field">
            <label for="set-lang">{{ t("settings.language") }}</label>
            <select id="set-lang" :value="form.language" @change="onLanguage">
              <option value="en">{{ t("settings.langEn") }}</option>
              <option value="fa">{{ t("settings.langFa") }}</option>
            </select>
          </div>
          <div class="field">
            <label for="set-mode">{{ t("settings.mode") }}</label>
            <select id="set-mode" v-model="form.mode">
              <option value="rule">{{ t("mode.rule") }}</option>
              <option value="global">{{ t("mode.global") }}</option>
              <option value="direct">{{ t("mode.direct") }}</option>
            </select>
          </div>
          <label class="checkbox">
            <input v-model="form.startMinimized" type="checkbox" />
            <span class="box" />
            <span>{{ t("settings.startMinimized") }}</span>
          </label>
          <label class="checkbox">
            <input v-model="form.autoConnect" type="checkbox" />
            <span class="box" />
            <span>{{ t("settings.autoConnect") }}</span>
          </label>
          <label class="checkbox">
            <input v-model="form.systemProxyOnStart" type="checkbox" />
            <span class="box" />
            <span>{{ t("settings.systemProxyOnStart") }}</span>
          </label>
          <label class="checkbox">
            <input v-model="form.allowLan" type="checkbox" />
            <span class="box" />
            <span>{{ t("settings.allowLan") }}</span>
          </label>
          <label class="checkbox">
            <input :checked="autostart" type="checkbox" @change="onAutostart" />
            <span class="box" />
            <span>{{ t("settings.autostart") }}</span>
          </label>
          <!-- Bypass list (#218): the OS-level ProxyOverride entries used
               whenever our system proxy is enabled. Saved entries are
               re-applied to the registry immediately (backend Save). -->
          <div class="field span-all">
            <label for="set-bypass">{{ t("settings.bypassList") }}</label>
            <textarea
              id="set-bypass"
              v-model="bypassText"
              rows="6"
              class="mono"
              spellcheck="false"
              :placeholder="'localhost\n127.*\n192.168.*\n<local>\n*.corp.example.com'"
            />
            <span class="hint">{{ t("settings.bypassHint") }}</span>
            <div style="margin-top: 8px">
              <button class="btn sm" type="button" :disabled="bypassRestoring" @click="restoreBypassDefaults">
                {{ t("settings.bypassRestore") }}
              </button>
            </div>
          </div>
        </div>

        <!-- LAN proxy discovery (#181); stored inverted, see settings.go -->
        <div style="margin-top: 12px; padding-top: 10px; border-top: 1px solid var(--border)">
          <label class="checkbox">
            <input
              type="checkbox"
              :checked="!form.discovery.disabled"
              @change="form.discovery.disabled = !($event.target as HTMLInputElement).checked"
            />
            <span class="box" />
            <span>{{ t("discovery.setting") }}</span>
          </label>
          <p class="hint" style="margin: 8px 0 0">{{ t("discovery.settingDesc") }}</p>
        </div>

        <!-- LAN hardening (#155): scope + protect the shared inbound -->
        <div v-if="form.allowLan" style="margin-top: 12px; padding-top: 10px; border-top: 1px solid var(--border)">
          <p class="hint" style="margin: 0 0 8px">{{ t("settings.lanHardHint") }}</p>
          <div class="form-grid">
            <div class="field">
              <label for="lan-allowed">{{ t("settings.lanAllowed") }}</label>
              <textarea id="lan-allowed" class="mono" rows="2" :value="linesOf(form.lan?.allowedIps)" placeholder="192.168.1.0/24" @change="form.lan.allowedIps = setLines(evLines($event))" />
            </div>
            <div class="field">
              <label for="lan-disallowed">{{ t("settings.lanDisallowed") }}</label>
              <textarea id="lan-disallowed" class="mono" rows="2" :value="linesOf(form.lan?.disallowedIps)" placeholder="192.168.1.66/32" @change="form.lan.disallowedIps = setLines(evLines($event))" />
            </div>
            <div class="field">
              <label for="lan-auth">{{ t("settings.lanAuth") }}</label>
              <textarea id="lan-auth" class="mono" rows="2" :value="linesOf(form.lan?.authentication)" placeholder="user:password" @change="form.lan.authentication = setLines(evLines($event))" />
            </div>
            <div class="field">
              <label for="lan-skip">{{ t("settings.lanSkip") }}</label>
              <textarea id="lan-skip" class="mono" rows="2" :value="linesOf(form.lan?.skipAuthPrefixes)" placeholder="192.168.1.0/24" @change="form.lan.skipAuthPrefixes = setLines(evLines($event))" />
            </div>
          </div>
        </div>

        <!-- system proxy guard (#47) -->
        <div style="margin-top: 12px; padding-top: 10px; border-top: 1px solid var(--border)">
          <div class="form-grid">
            <label class="checkbox">
              <input v-model="form.proxyGuard.enable" type="checkbox" />
              <span class="box" />
              <span>{{ t("guard.enable") }}</span>
            </label>
            <label class="checkbox">
              <input v-model="form.proxyGuard.killSwitch" type="checkbox" />
              <span class="box" />
              <span>{{ t("guard.killSwitch") }}</span>
            </label>
            <div class="field" style="max-width: 180px">
              <label for="guard-interval">{{ t("guard.interval") }}</label>
              <input id="guard-interval" v-model.number="form.proxyGuard.intervalSec" type="number" min="3" max="300" />
            </div>
          </div>
          <p class="hint" style="margin: 8px 0 0">{{ t("guard.desc") }}</p>
          <div v-if="store.proxyGuard" class="row" style="margin-top: 8px; gap: 8px">
            <span v-if="store.proxyGuard.armed" class="badge success">
              {{ t("guard.activeChip", { n: store.proxyGuard.reappliedToday }) }}
            </span>
            <span v-else-if="form.proxyGuard.enable" class="badge">{{ t("guard.idleChip") }}</span>
          </div>
        </div>
      </section>

      <!-- Ports -->
      <section class="panel">
        <button class="section-head" :aria-expanded="open.ports" @click="open.ports = !open.ports">
          <IconChevron :size="14" class="chev" :class="{ open: open.ports }" />
          {{ t("settings.secPorts") }}
        </button>
        <div v-if="open.ports" class="form-grid" style="margin-top: 12px">
          <div class="field">
            <label for="port-mixed">{{ t("settings.portMixed") }}</label>
            <input id="port-mixed" v-model.number="form.ports.mixed" type="number" min="1" max="65535" />
          </div>
          <div class="field">
            <label for="port-ctrl">{{ t("settings.portController") }}</label>
            <input id="port-ctrl" v-model.number="form.ports.controller" type="number" min="1" max="65535" />
          </div>
          <div class="field">
            <label for="port-speed">{{ t("settings.portSpeedTest") }}</label>
            <input id="port-speed" v-model.number="form.ports.speedTest" type="number" min="1" max="65535" />
          </div>
        </div>

        <!-- Custom inbound listeners (#212) -->
        <div v-if="open.ports" style="margin-top: 14px; padding-top: 10px; border-top: 1px solid var(--border)">
          <div class="row" style="justify-content: space-between">
            <h3 class="sub-head">{{ t("settings.listeners") }}</h3>
            <span v-if="form.listeners?.length" class="badge accent">{{ form.listeners.length }}</span>
          </div>
          <p class="hint" style="margin: 4px 0 8px">{{ t("settings.listenersHint") }}</p>
          <div v-if="!form.listeners?.length" class="dim" style="padding: 4px 0 8px">{{ t("settings.listenersEmpty") }}</div>
          <div v-for="(l, i) in form.listeners" :key="i" class="listener-row">
            <div class="row" style="gap: 6px; flex-wrap: wrap; align-items: center">
              <select v-model="l.kind" class="input" style="width: 110px" :aria-label="t('settings.listenersKind')">
                <option value="mixed">mixed</option>
                <option value="socks">socks</option>
                <option value="http">http</option>
              </select>
              <input v-model.number="l.port" type="number" min="1024" max="65535" style="width: 100px" :aria-label="t('settings.listenersPort')" />
              <select v-model="l.listen" class="input mono" style="width: 150px" :aria-label="t('settings.listenersListen')">
                <option value="127.0.0.1">127.0.0.1</option>
                <option value="0.0.0.0">0.0.0.0</option>
              </select>
              <label v-if="l.kind !== 'http'" class="checkbox" :title="t('settings.listenersUdp')">
                <input v-model="l.udp" type="checkbox" />
                <span class="box" />
                <span>UDP</span>
              </label>
              <label class="checkbox" :title="t('settings.listenersEnabled')">
                <input v-model="l.enabled" type="checkbox" />
                <span class="box" />
                <span>{{ t("settings.listenersEnabled") }}</span>
              </label>
              <button class="btn-icon" :aria-label="t('common.delete')" :title="t('common.delete')" @click="removeListener(i)">
                <IconTrash :size="13" />
              </button>
            </div>
            <p v-if="listenerOpenRelay(l)" class="hint warn-hint">{{ t("settings.listenersRelayWarn") }}</p>
            <div v-for="(u, j) in l.users" :key="j" class="row" style="gap: 6px; margin-top: 5px; align-items: center">
              <input v-model="u.username" class="input mono" style="width: 140px" :placeholder="t('settings.listenersUser')" :aria-label="t('settings.listenersUser')" />
              <input v-model="u.password" type="password" class="input mono" style="width: 140px" :placeholder="t('settings.listenersPass')" :aria-label="t('settings.listenersPass')" />
              <button class="btn-icon" :aria-label="t('common.delete')" :title="t('common.delete')" @click="removeListenerUser(l, j)">
                <IconTrash :size="13" />
              </button>
            </div>
            <button class="btn sm" style="margin-top: 6px" @click="addListenerUser(l)">
              <IconPlus :size="13" />
              {{ t("settings.listenersAddUser") }}
            </button>
          </div>
          <button class="btn sm" style="margin-top: 6px" @click="addListener()">
            <IconPlus :size="13" />
            {{ t("settings.listenersAdd") }}
          </button>
        </div>
      </section>

      <!-- Testing -->
      <section class="panel">
        <button class="section-head" :aria-expanded="open.testing" @click="open.testing = !open.testing">
          <IconChevron :size="14" class="chev" :class="{ open: open.testing }" />
          {{ t("settings.secTesting") }}
        </button>
        <div v-if="open.testing" class="form-grid" style="margin-top: 12px">
          <div class="field span-all">
            <label for="t-url">{{ t("settings.testUrl") }}</label>
            <input id="t-url" v-model="form.test.url" type="text" class="mono" />
          </div>
          <div class="field">
            <label for="t-timeout">{{ t("settings.timeout") }} ({{ t("common.ms") }})</label>
            <input id="t-timeout" v-model.number="form.test.timeoutMs" type="number" min="100" max="10000" step="100" />
          </div>
          <div class="field">
            <label for="t-streams">{{ t("settings.streams") }} (1–16)</label>
            <input id="t-streams" v-model.number="form.test.speedStreams" type="number" min="1" max="16" />
          </div>
          <div class="field span-all">
            <label for="t-speedurl">{{ t("settings.speedUrl") }}</label>
            <input id="t-speedurl" v-model="form.test.speedUrl" type="text" class="mono" />
          </div>
          <div class="field span-all">
            <label for="t-upurl">{{ t("settings.uploadUrl") }}</label>
            <input id="t-upurl" v-model="form.test.speedUploadUrl" type="text" class="mono" />
          </div>
          <div class="field">
            <label for="t-maxsec">{{ t("settings.maxSeconds") }}</label>
            <input id="t-maxsec" v-model.number="form.test.speedMaxSeconds" type="number" min="1" max="120" />
          </div>
          <div class="field">
            <label for="t-maxmb">{{ t("settings.maxMb") }} (MB)</label>
            <input id="t-maxmb" v-model.number="form.test.speedMaxMb" type="number" min="1" max="4096" />
          </div>
          <label class="checkbox">
            <input v-model="form.test.uploadTest" type="checkbox" />
            <span class="box" />
            <span>{{ t("settings.uploadTest") }}</span>
          </label>
        </div>
      </section>

      <!-- Failover -->
      <section class="panel">
        <button class="section-head" :aria-expanded="open.failover" @click="open.failover = !open.failover">
          <IconChevron :size="14" class="chev" :class="{ open: open.failover }" />
          {{ t("settings.secFailover") }}
        </button>
        <div v-if="open.failover" class="form-grid" style="margin-top: 12px">
          <label class="checkbox">
            <input v-model="form.failover.enable" type="checkbox" />
            <span class="box" />
            <span>{{ t("settings.failoverEnable") }}</span>
          </label>
          <div class="field">
            <label for="fo-interval">{{ t("settings.failoverInterval") }} ({{ t("common.seconds") }})</label>
            <input id="fo-interval" v-model.number="form.failover.intervalSec" type="number" min="15" max="600" />
          </div>
          <div class="field">
            <label for="fo-timeout">{{ t("settings.failoverTimeout") }} ({{ t("common.ms") }})</label>
            <input id="fo-timeout" v-model.number="form.failover.timeoutMs" type="number" min="200" max="10000" step="100" />
          </div>
          <div class="field">
            <label for="fo-strikes">{{ t("settings.failoverStrikes") }}</label>
            <input id="fo-strikes" v-model.number="form.failover.strikes" type="number" min="1" max="10" />
          </div>
          <div class="field">
            <label for="fo-cooldown">{{ t("settings.failoverCooldown") }} ({{ t("common.seconds") }})</label>
            <input id="fo-cooldown" v-model.number="form.failover.cooldownSec" type="number" min="0" max="3600" />
          </div>
        </div>
      </section>

      <!-- Core -->
      <section class="panel">
        <button class="section-head" :aria-expanded="open.core" @click="open.core = !open.core">
          <IconChevron :size="14" class="chev" :class="{ open: open.core }" />
          {{ t("settings.secCore") }}
        </button>
        <div v-if="open.core" class="form-grid" style="margin-top: 12px">
          <div class="field">
            <label for="core-channel">{{ t("settings.coreChannel") }}</label>
            <select id="core-channel" v-model="form.core.channel">
              <option value="stable">{{ t("settings.channelStable") }}</option>
              <option value="alpha">{{ t("settings.channelAlpha") }}</option>
            </select>
          </div>
          <div class="field">
            <label for="core-interval">{{ t("settings.coreUpdateInterval") }} ({{ t("common.hours") }})</label>
            <input id="core-interval" v-model.number="form.core.updateIntervalH" type="number" min="0" max="720" />
          </div>
          <label class="checkbox">
            <input v-model="form.core.autoUpdate" type="checkbox" />
            <span class="box" />
            <span>{{ t("settings.coreAutoUpdate") }}</span>
          </label>
          <div class="field span-all">
            <label for="core-ghproxy">{{ t("settings.ghProxy") }}</label>
            <input id="core-ghproxy" v-model="form.core.ghProxyPrefix" type="text" class="mono" placeholder="https://gh-proxy.com/" />
            <span class="hint">{{ t("settings.ghProxyHint") }}</span>
          </div>
          <!-- Web dashboard (#219): the core serves the selected dashboard
               at /ui/ on the controller port and downloads the zip itself on
               first start (mirror-aware URL baked into the config). -->
          <div class="field span-all">
            <label for="core-dashboard">{{ t("settings.dashboard") }}</label>
            <div class="row" style="display: flex; gap: 8px; align-items: center">
              <select id="core-dashboard" v-model="form.core.dashboard" style="flex: 1">
                <option value="">{{ t("settings.dashboardOff") }}</option>
                <option value="metacubexd">metacubexd</option>
                <option value="zashboard">zashboard</option>
              </select>
              <button
                v-if="form.core.dashboard"
                class="btn sm"
                type="button"
                :disabled="!engineRunning()"
                :title="engineRunning() ? '' : t('toast.dashboardNeedsEngine')"
                @click="openDashboard"
              >
                {{ t("settings.dashboardOpen") }}
              </button>
            </div>
            <span class="hint">{{ t("settings.dashboardHint") }}</span>
          </div>
        </div>
      </section>

      <!-- Geo databases (#106) -->
      <section class="panel">
        <button class="section-head" :aria-expanded="open.geo" @click="open.geo = !open.geo">
          <IconChevron :size="14" class="chev" :class="{ open: open.geo }" />
          {{ t("settings.secGeo") }}
        </button>
        <div v-if="open.geo" class="form-grid" style="margin-top: 12px">
          <div class="field">
            <label for="geo-mirror">{{ t("settings.geoMirror") }}</label>
            <select id="geo-mirror" v-model="form.geo.mirror">
              <option v-for="m in GEO_MIRRORS" :key="m" :value="m">{{ t(`settings.geoMirror.${m || 'jsdelivr'}`) }}</option>
            </select>
            <span class="hint">{{ t("settings.geoMirrorHint") }}</span>
          </div>
          <div class="field span-all" style="align-self: end">
            <button class="btn sm" :disabled="geoBusy || store.engineBusy" @click="updateGeoNow()">
              <span v-if="geoBusy" class="spinner" style="width: 12px; height: 12px" />
              <IconRefresh v-else :size="13" />
              {{ t("settings.geoUpdateNow") }}
            </button>
          </div>
        </div>
      </section>

      <!-- DNS -->
      <section class="panel">
        <button class="section-head" :aria-expanded="open.dns" @click="open.dns = !open.dns">
          <IconChevron :size="14" class="chev" :class="{ open: open.dns }" />
          {{ t("settings.secDns") }}
        </button>
        <div v-if="open.dns" style="margin-top: 12px" class="form-grid">
          <label class="checkbox">
            <input v-model="form.dns.override" type="checkbox" />
            <span class="box" />
            <span>{{ t("settings.dnsOverride") }}</span>
          </label>
          <div class="field">
            <label for="dns-mode">{{ t("settings.dnsMode") }}</label>
            <select id="dns-mode" v-model="form.dns.mode">
              <option value="fake-ip">fake-ip</option>
              <option value="redir-host">redir-host</option>
            </select>
            <span class="hint">{{ t("settings.dnsModeHint") }}</span>
          </div>
          <label class="checkbox">
            <input v-model="form.dns.ipv6" type="checkbox" />
            <span class="box" />
            <span>{{ t("settings.dnsIpv6") }}</span>
          </label>
          <div class="field span-all">
            <label for="dns-ns">{{ t("settings.dnsNameservers") }}</label>
            <textarea id="dns-ns" v-model="dnsText" rows="4" :placeholder="'https://dns.google/dns-query\n8.8.8.8'" />
            <span class="hint">{{ t("settings.dnsHint") }}</span>
          </div>
        </div>
      </section>

      <!-- Connection defaults (#96): v2rayNG core-settings parity -->
      <section class="panel">
        <button class="section-head" :aria-expanded="open.nodes" @click="open.nodes = !open.nodes">
          <IconChevron :size="14" class="chev" :class="{ open: open.nodes }" />
          {{ t("settings.secNodes") }}
        </button>
        <div v-if="open.nodes" style="margin-top: 12px" class="form-grid">
          <p class="hint span-all" style="margin: 0">{{ t("settings.nodesDesc") }}</p>
          <label class="checkbox">
            <input v-model="form.nodes.udp" type="checkbox" />
            <span class="box" />
            <span>{{ t("settings.nodesUdp") }}</span>
          </label>
          <label class="checkbox">
            <input v-model="form.nodes.skipCertVerify" type="checkbox" />
            <span class="box" />
            <span>{{ t("settings.nodesInsecure") }}</span>
          </label>
          <div class="field">
            <label for="nodes-ipver">{{ t("settings.nodesIpVersion") }}</label>
            <select id="nodes-ipver" v-model="form.nodes.ipVersion">
              <option value="">{{ t("settings.nodesDefault") }}</option>
              <option value="dual">dual</option>
              <option value="ipv4">ipv4</option>
              <option value="ipv6">ipv6</option>
              <option value="ipv4-prefer">ipv4-prefer</option>
              <option value="ipv6-prefer">ipv6-prefer</option>
            </select>
          </div>
          <div class="field">
            <label for="nodes-fp">{{ t("settings.nodesFingerprint") }}</label>
            <select id="nodes-fp" v-model="form.nodes.clientFingerprint">
              <option value="">{{ t("settings.nodesDefault") }}</option>
              <option value="chrome">chrome</option>
              <option value="firefox">firefox</option>
              <option value="safari">safari</option>
              <option value="ios">iOS</option>
              <option value="android">android</option>
              <option value="edge">edge</option>
              <option value="360">360</option>
              <option value="qq">QQ</option>
              <option value="random">random</option>
            </select>
            <span class="hint">{{ t("settings.nodesFingerprintHint") }}</span>
          </div>
          <div class="field span-all" style="padding-top: 8px; border-top: 1px solid var(--border)">
            <label class="checkbox">
              <input v-model="form.nodes.smuxEnable" type="checkbox" />
              <span class="box" />
              <span>{{ t("settings.nodesMux") }}</span>
            </label>
            <span class="hint">{{ t("settings.nodesMuxHint") }}</span>
          </div>
          <template v-if="form.nodes.smuxEnable">
            <div class="field">
              <label for="nodes-mux-proto">{{ t("settings.nodesMuxProtocol") }}</label>
              <select id="nodes-mux-proto" v-model="form.nodes.smuxProtocol">
                <option value="smux">smux</option>
                <option value="yamux">yamux</option>
                <option value="h2mux">h2mux</option>
              </select>
            </div>
            <div class="field">
              <label for="nodes-mux-conn">{{ t("settings.nodesMuxConnections") }}</label>
              <input id="nodes-mux-conn" v-model.number="form.nodes.smuxMaxConnections" type="number" min="0" max="64" />
            </div>
            <label class="checkbox">
              <input v-model="form.nodes.smuxPadding" type="checkbox" />
              <span class="box" />
              <span>{{ t("settings.nodesMuxPadding") }}</span>
            </label>
          </template>
          <div class="field span-all" style="padding-top: 8px; border-top: 1px solid var(--border)">
            <label class="checkbox">
              <input v-model="kcpTouched" type="checkbox" />
              <span class="box" />
              <span>{{ t("settings.kcpEnable") }}</span>
            </label>
            <span class="hint">{{ t("settings.kcpHint") }}</span>
          </div>
          <template v-if="kcpTouched">
            <div class="field">
              <label for="kcp-mtu">MTU</label>
              <input id="kcp-mtu" v-model.number="form.kcp.mtu" type="number" min="300" max="1400" />
            </div>
            <div class="field">
              <label for="kcp-tti">TTI (ms)</label>
              <input id="kcp-tti" v-model.number="form.kcp.tti" type="number" min="10" max="100" />
            </div>
            <div class="field">
              <label for="kcp-up">{{ t("settings.kcpUplink") }}</label>
              <input id="kcp-up" v-model.number="form.kcp.uplinkCapacity" type="number" min="0" max="1000" />
            </div>
            <div class="field">
              <label for="kcp-down">{{ t("settings.kcpDownlink") }}</label>
              <input id="kcp-down" v-model.number="form.kcp.downlinkCapacity" type="number" min="0" max="1000" />
            </div>
            <label class="checkbox">
              <input v-model="form.kcp.congestion" type="checkbox" />
              <span class="box" />
              <span>{{ t("settings.kcpCongestion") }}</span>
            </label>
            <div class="field">
              <label for="kcp-seed">{{ t("settings.kcpSeed") }}</label>
              <input id="kcp-seed" v-model="form.kcp.seed" type="text" class="mono" />
            </div>
          </template>
        </div>
      </section>

      <!-- Sniffing (#96) -->
      <section class="panel">
        <button class="section-head" :aria-expanded="open.sniffer" @click="open.sniffer = !open.sniffer">
          <IconChevron :size="14" class="chev" :class="{ open: open.sniffer }" />
          {{ t("settings.secSniffer") }}
        </button>
        <div v-if="open.sniffer" style="margin-top: 12px" class="form-grid">
          <label class="checkbox">
            <input v-model="form.sniffer.enable" type="checkbox" />
            <span class="box" />
            <span>{{ t("settings.sniffEnable") }}</span>
          </label>
          <template v-if="form.sniffer.enable">
            <label class="checkbox">
              <input v-model="form.sniffer.tls" type="checkbox" />
              <span class="box" />
              <span>TLS</span>
            </label>
            <label class="checkbox">
              <input v-model="form.sniffer.http" type="checkbox" />
              <span class="box" />
              <span>HTTP</span>
            </label>
            <label class="checkbox">
              <input v-model="form.sniffer.quic" type="checkbox" />
              <span class="box" />
              <span>QUIC</span>
            </label>
            <label class="checkbox span-all">
              <input v-model="form.sniffer.overrideDest" type="checkbox" />
              <span class="box" />
              <span>{{ t("settings.sniffOverride") }}</span>
            </label>
            <p class="hint span-all" style="margin: 0">{{ t("settings.sniffHint") }}</p>
          </template>

          <!-- DNS override surface (#152): hosts, split DNS, fake-ip filter -->
          <div style="margin-top: 12px; padding-top: 10px; border-top: 1px solid var(--border)">
            <p class="hint" style="margin: 0 0 8px">{{ t("settings.dnsAdvHint") }}</p>
            <div class="form-grid">
              <div class="field">
                <label for="dns-hosts">{{ t("settings.dnsHosts") }}</label>
                <textarea id="dns-hosts" class="mono" rows="3" :value="mapText(form.dns?.hosts)" placeholder="router.home: 192.168.1.1\nads.example.com: 0.0.0.0" @change="form.dns.hosts = setMapText(evLines($event))" />
              </div>
              <div class="field">
                <label for="dns-policy">{{ t("settings.dnsPolicy") }}</label>
                <textarea id="dns-policy" class="mono" rows="3" :value="mapText(form.dns?.nameserverPolicy)" placeholder="+.bank.example: https://doh.bank/dns-query" @change="form.dns.nameserverPolicy = setMapText(evLines($event))" />
              </div>
              <div class="field span-all">
                <label for="dns-fakefilter">{{ t("settings.dnsFakeFilter") }}</label>
                <textarea id="dns-fakefilter" class="mono" rows="2" :value="linesOf(form.dns?.fakeIpFilterExtra)" placeholder="+.bank.example\ntime.windows.com" @change="form.dns.fakeIpFilterExtra = setLines(evLines($event))" />
              </div>
            </div>
          </div>
        </div>
      </section>

      <!-- TUN -->
      <section class="panel">
        <button class="section-head" :aria-expanded="open.tun" @click="open.tun = !open.tun">
          <IconChevron :size="14" class="chev" :class="{ open: open.tun }" />
          {{ t("settings.secTun") }}
        </button>
        <div v-if="open.tun" style="margin-top: 12px" class="form-grid">
          <label class="checkbox">
            <input
              v-model="form.tun.enable"
              type="checkbox"
              :disabled="store.elevatedKnown && !store.elevated && !serviceRunning"
            />
            <span class="box" />
            <span>{{ t("settings.tunEnable") }}</span>
          </label>
          <div class="field">
            <label for="tun-stack">{{ t("settings.tunStack") }}</label>
            <select id="tun-stack" v-model="form.tun.stack" :disabled="store.elevatedKnown && !store.elevated && !serviceRunning">
              <option value="system">system</option>
              <option value="gvisor">gvisor</option>
              <option value="mixed">mixed</option>
            </select>
          </div>
          <div class="field" style="max-width: 180px">
            <label for="tun-mtu">{{ t("settings.tunMtu") }}</label>
            <input id="tun-mtu" v-model.number="form.tun.mtu" type="number" min="0" max="65535" placeholder="0" />
          </div>
          <div class="field" style="max-width: 200px">
            <label for="tun-cc">{{ t("settings.tunCongestion") }}</label>
            <select id="tun-cc" v-model="form.tun.congestionController">
              <option value="">{{ t("settings.tunCongestionDefault") }}</option>
              <option value="bbr">bbr</option>
              <option value="cubic">cubic</option>
            </select>
          </div>
          <label class="checkbox">
            <input v-model="form.tun.strictRoute" type="checkbox" />
            <span class="box" />
            <span>{{ t("settings.tunStrict") }}</span>
          </label>
          <label class="checkbox">
            <input v-model="form.tun.ein" type="checkbox" />
            <span class="box" />
            <span>{{ t("settings.tunEin") }}</span>
          </label>
          <div class="field span-all">
            <label for="tun-exclude">{{ t("settings.tunRouteExclude") }}</label>
            <textarea
              id="tun-exclude"
              class="mono"
              rows="3"
              :value="linesOf(form.tun.routeExcludeAddress)"
              :placeholder="'192.168.50.0/24\n10.8.0.0/16'"
              @change="form.tun.routeExcludeAddress = setLines(evLines($event))"
            />
            <p class="hint" style="margin: 4px 0 0">{{ t("settings.tunRouteExcludeHint") }}</p>
          </div>
          <div v-if="store.elevatedKnown && !store.elevated && !serviceRunning" class="warn-box span-all">
            <IconWarn :size="15" />
            <span>{{ t("settings.tunNeedsAdminOrService") }}</span>
          </div>
          <div v-else-if="store.elevatedKnown && !store.elevated && serviceRunning" class="hint span-all" style="display: flex; align-items: center; gap: 6px">
            <IconCheck :size="14" />
            <span>{{ t("settings.tunViaService") }}</span>
          </div>

          <!-- TUN service mode (#14): one UAC prompt at install, never after -->
          <div v-if="tunSvc?.supported" class="span-all" style="margin-top: 10px; padding-top: 10px; border-top: 1px solid var(--border)">
            <div v-if="tunSvc.installed" class="row" style="gap: 8px; align-items: center; flex-wrap: wrap">
              <span class="dim small">{{ t("settings.tunService.label") }}</span>
              <span v-if="tunSvc.running" class="badge success">{{ t("settings.tunService.running") }}</span>
              <span v-else class="badge">{{ t("settings.tunService.installedStopped") }}</span>
              <span v-if="tunSvc.version" class="mono dim small">v{{ tunSvc.version }}</span>
              <button class="btn sm" :disabled="tunSvcBusy" @click="uninstallTunService">
                {{ t("settings.tunService.uninstall") }}
              </button>
            </div>
            <div v-else class="row" style="gap: 8px; align-items: center">
              <span class="dim small">{{ t("settings.tunService.label") }}</span>
              <span class="badge warn">{{ t("settings.tunService.notInstalled") }}</span>
              <button class="btn sm" :disabled="tunSvcBusy" @click="installTunService">
                {{ t("settings.tunService.install") }}
              </button>
            </div>
            <p class="hint" style="margin: 8px 0 0">{{ t("settings.tunService.desc") }}</p>
          </div>
        </div>
      </section>

      <!-- Proxy mode (#15): off / system / PAC -->
      <section class="panel">
        <button class="section-head" :aria-expanded="open.proxy" @click="open.proxy = !open.proxy">
          <IconChevron :size="14" class="chev" :class="{ open: open.proxy }" />
          {{ t("settings.secProxy") }}
        </button>
        <div v-if="open.proxy" style="margin-top: 12px" class="form-grid">
          <div class="field span-all">
            <label>{{ t("settings.proxyModeLabel") }}</label>
            <div class="row" style="gap: 8px; flex-wrap: wrap">
              <button
                v-for="m in PROXY_MODES"
                :key="m"
                class="btn sm"
                :class="{ primary: currentMode === m }"
                :disabled="store.proxyModeBusy"
                @click="applyMode(m)"
              >
                {{ t(`proxyMode.${m}`) }}
              </button>
              <span v-if="pacUrl" class="badge success mono">{{ t("settings.pacActive", { url: pacUrl }) }}</span>
              <span v-else-if="currentMode === 'pac'" class="badge warn">{{ t("settings.pacIdle") }}</span>
            </div>
            <p class="hint" style="margin: 8px 0 0">{{ t("settings.proxyModeHint") }}</p>
          </div>
          <div class="field">
            <label for="pac-port">{{ t("settings.pacPort") }}</label>
            <input id="pac-port" v-model.number="form.pac.port" type="number" min="1024" max="65535" />
          </div>
          <p class="hint span-all" style="margin: 0">{{ t("settings.pacPortAppliedNote") }}</p>
          <div class="field span-all">
            <label for="pac-script">{{ t("settings.pacScript") }}<span v-if="pacScriptDirty" class="dim"> *</span></label>
            <textarea
              id="pac-script"
              v-model="pacScript"
              class="mono"
              rows="10"
              spellcheck="false"
              style="width: 100%; resize: vertical"
              @input="markPacDirty"
            />
            <p class="hint">{{ t("settings.pacScriptHint") }}</p>
            <div class="row" style="gap: 8px; margin-top: 8px">
              <button class="btn sm" :disabled="store.proxyModeBusy || !pacScriptDirty" @click="saveScript">
                {{ t("settings.pacSave") }}
              </button>
              <button class="btn sm ghost" :disabled="store.proxyModeBusy" @click="resetScript">
                {{ t("settings.pacReset") }}
              </button>
            </div>
          </div>
        </div>
      </section>

      <!-- Subscriptions -->
      <section class="panel">
        <button class="section-head" :aria-expanded="open.subscriptions" @click="open.subscriptions = !open.subscriptions">
          <IconChevron :size="14" class="chev" :class="{ open: open.subscriptions }" />
          {{ t("settings.secSubscriptions") }}
        </button>
        <div v-if="open.subscriptions" class="form-grid" style="margin-top: 12px">
          <div class="field">
            <label for="sub-interval">{{ t("settings.subDefaultInterval") }} ({{ t("common.hours") }})</label>
            <input id="sub-interval" v-model.number="form.subscription.defaultIntervalH" type="number" min="0" max="720" />
          </div>
          <label class="checkbox">
            <input v-model="form.subscription.updateViaProxy" type="checkbox" />
            <span class="box" />
            <span>{{ t("settings.subViaProxy") }}</span>
          </label>
        </div>
      </section>

      <!-- Routing overrides (#50 / #10) -->
      <section class="panel">
        <button class="section-head" :aria-expanded="open.routing" @click="open.routing = !open.routing">
          <IconChevron :size="14" class="chev" :class="{ open: open.routing }" />
          {{ t("settings.secRouting") }}
          <span v-if="form.routingOverrides?.length" class="badge accent">{{ form.routingOverrides.length }}</span>
        </button>
        <div v-if="open.routing" style="margin-top: 12px">
          <p class="hint" style="margin: 0 0 10px">{{ t("settings.routingDesc") }}</p>

          <div class="row" style="gap: 6px 18px; margin-bottom: 10px; flex-wrap: wrap">
            <label v-for="c in BYPASS" :key="c" class="checkbox">
              <input :checked="bypassOn(c)" type="checkbox" @change="toggleBypass(c)" />
              <span class="box" />
              <span>{{ t(`settings.bypass.${c}`) }}</span>
            </label>
          </div>

          <div v-if="!form.routingOverrides?.length" class="dim" style="padding: 6px 0 10px">
            {{ t("settings.routingEmpty") }}
          </div>

          <div v-for="(o, i) in form.routingOverrides" :key="i" class="row" style="gap: 6px; margin-bottom: 6px">
            <select v-model="o.type" class="input" style="width: 140px" :aria-label="t('settings.routingType')">
              <option v-for="ty in OV_TYPES" :key="ty" :value="ty">{{ t(`settings.routingType.${ty}`) }}</option>
            </select>
            <input
              v-model="o.pattern"
              class="input mono"
              :placeholder="i === 0 ? 'openai.com / telegram.exe' : ''"
              style="flex: 1; min-width: 120px"
              :aria-label="t('settings.routingPattern')"
            />
            <input
              v-model="o.target"
              class="input mono"
              list="ov-targets"
              :placeholder="t('settings.routingTarget')"
              style="flex: 1; min-width: 120px"
              :aria-label="t('settings.routingTarget')"
            />
            <button
              class="btn-icon"
              :disabled="i === 0"
              :aria-label="t('routing.moveUp')"
              :title="t('routing.moveUp')"
              @click="moveOverride(i, -1)"
            >
              <IconChevron :size="13" style="transform: rotate(-90deg)" />
            </button>
            <button
              class="btn-icon"
              :disabled="i === (form.routingOverrides?.length ?? 0) - 1"
              :aria-label="t('routing.moveDown')"
              :title="t('routing.moveDown')"
              @click="moveOverride(i, 1)"
            >
              <IconChevron :size="13" style="transform: rotate(90deg)" />
            </button>
            <button class="btn-icon" :aria-label="t('common.delete')" :title="t('common.delete')" @click="removeOverride(i)">
              <IconTrash :size="13" />
            </button>
          </div>
          <datalist id="ov-targets">
            <option v-for="tg in targetOptions" :key="tg" :value="tg" />
          </datalist>

          <div class="row" style="gap: 8px; margin-top: 10px">
            <button class="btn sm" @click="addOverride()">
              <IconPlus :size="13" />
              {{ t("settings.routingAdd") }}
            </button>
            <button class="btn sm" :disabled="!form.routingOverrides?.length" @click="exportOverrides()">
              {{ t("settings.routingExport") }}
            </button>
            <button class="btn sm" @click="ovFile?.click()">{{ t("settings.routingImport") }}</button>
            <input ref="ovFile" type="file" accept=".yaml,.yml,.txt" style="display: none" @change="importOverrides" />
          </div>
          <p class="hint" style="margin: 10px 0 0">{{ t("settings.routingHint") }}</p>

          <!-- Auto-group node filtering (#175) -->
          <div style="margin-top: 14px; padding-top: 10px; border-top: 1px solid var(--border)">
            <h3 class="sub-head">{{ t("settings.autoFilterTitle") }}</h3>
            <p class="hint" style="margin: 4px 0 8px">{{ t("settings.autoFilterHint") }}</p>
            <div class="form-grid">
              <div class="field">
                <label for="auto-filter">{{ t("settings.autoFilter") }}</label>
                <input id="auto-filter" v-model="form.routing.autoFilter" class="input mono" placeholder="(?i)IEPL|HK" />
              </div>
              <div class="field">
                <label for="auto-exclude">{{ t("settings.autoExcludeFilter") }}</label>
                <input id="auto-exclude" v-model="form.routing.autoExcludeFilter" class="input mono" placeholder="(?i)expired|expired" />
              </div>
            </div>
          </div>

          <!-- Rule providers (#115) -->
          <div style="margin-top: 14px; padding-top: 10px; border-top: 1px solid var(--border)">
            <div class="row" style="justify-content: space-between">
              <h3 class="sub-head">{{ t("settings.ruleProviders") }}</h3>
              <span v-if="form.ruleProviders?.length" class="badge accent">{{ form.ruleProviders.length }}</span>
            </div>
            <p class="hint" style="margin: 4px 0 8px">{{ t("settings.rpHint") }}</p>
            <div v-if="!form.ruleProviders?.length" class="dim" style="padding: 4px 0 8px">{{ t("settings.rpEmpty") }}</div>
            <div v-for="(r, i) in form.ruleProviders" :key="i" class="row" style="gap: 6px; margin-bottom: 6px; flex-wrap: wrap; align-items: center">
              <input v-model="r.name" class="input mono" style="width: 120px" :placeholder="t('settings.rpName')" :aria-label="t('settings.rpName')" />
              <select v-model="r.behavior" class="input" style="width: 110px" :aria-label="t('settings.rpBehavior')">
                <option value="domain">domain</option>
                <option value="ipcidr">ipcidr</option>
                <option value="classical">classical</option>
              </select>
              <select v-model="r.format" class="input" style="width: 90px" :aria-label="t('settings.rpFormat')">
                <option value="yaml">yaml</option>
                <option value="text">text</option>
                <option value="mrs">mrs</option>
              </select>
              <input v-model="r.url" class="input mono" style="flex: 1; min-width: 180px" placeholder="https://…/rules.yaml" :aria-label="t('settings.rpUrl')" />
              <input v-model="r.target" class="input mono" list="ov-targets" style="width: 140px" :placeholder="t('settings.rpTarget')" :aria-label="t('settings.rpTarget')" />
              <input v-model.number="r.intervalH" type="number" min="1" max="168" style="width: 76px" :aria-label="t('settings.rpInterval')" />
              <label class="checkbox" :title="t('settings.rpViaProxy')">
                <input v-model="r.viaProxy" type="checkbox" />
                <span class="box" />
                <span>{{ t("settings.rpViaProxy") }}</span>
              </label>
              <button class="btn-icon" :aria-label="t('common.delete')" :title="t('common.delete')" @click="removeRuleProvider(i)">
                <IconTrash :size="13" />
              </button>
            </div>
            <button class="btn sm" style="margin-top: 6px" @click="addRuleProvider()">
              <IconPlus :size="13" />
              {{ t("settings.rpAdd") }}
            </button>
          </div>

          <!-- Custom proxy-groups (#198) -->
          <div style="margin-top: 14px; padding-top: 10px; border-top: 1px solid var(--border)">
            <div class="row" style="justify-content: space-between">
              <h3 class="sub-head">{{ t("settings.customGroups") }}</h3>
              <span v-if="form.customGroups?.length" class="badge accent">{{ form.customGroups.length }}</span>
            </div>
            <p class="hint" style="margin: 4px 0 8px">{{ t("settings.cgHint") }}</p>
            <div v-if="!form.customGroups?.length" class="dim" style="padding: 4px 0 8px">{{ t("settings.cgEmpty") }}</div>
            <div v-for="(g, i) in form.customGroups" :key="i" class="row" style="gap: 6px; margin-bottom: 6px; flex-wrap: wrap; align-items: center">
              <input v-model="g.name" class="input mono" style="width: 130px" :placeholder="t('settings.cgName')" :aria-label="t('settings.cgName')" />
              <select v-model="g.type" class="input" style="width: 120px" :aria-label="t('settings.cgType')">
                <option value="select">select</option>
                <option value="url-test">url-test</option>
                <option value="fallback">fallback</option>
                <option value="load-balance">load-balance</option>
              </select>
              <input v-model="g.filter" class="input mono" style="flex: 1; min-width: 150px" placeholder="(?i)hk|hongkong" :aria-label="t('settings.cgFilter')" />
              <input v-model="g.excludeFilter" class="input mono" style="flex: 1; min-width: 130px" :placeholder="t('settings.cgExcludeFilter')" :aria-label="t('settings.cgExcludeFilter')" />
              <input v-model.number="g.intervalSec" type="number" min="0" max="86400" style="width: 84px" :aria-label="t('settings.cgInterval')" :disabled="g.type === 'select'" />
              <input v-if="g.type === 'url-test'" v-model.number="g.tolerance" type="number" min="0" max="1000" style="width: 76px" :aria-label="t('settings.cgTolerance')" />
              <select v-if="g.type === 'load-balance'" v-model="g.strategy" class="input" style="width: 150px" :aria-label="t('settings.cgStrategy')">
                <option value="">{{ t("settings.cgStrategy") }}…</option>
                <option value="round-robin">round-robin</option>
                <option value="consistent-hashing">consistent-hashing</option>
                <option value="sticky-sessions">sticky-sessions</option>
              </select>
              <input v-if="g.type !== 'select'" v-model="g.url" class="input mono" style="width: 170px" :placeholder="t('settings.cgUrl')" :aria-label="t('settings.cgUrl')" />
              <input v-if="g.type === 'select'" v-model="g.excludeType" class="input mono" style="width: 120px" placeholder="Shadowsocks|Http" :aria-label="t('settings.cgExcludeType')" />
              <label class="checkbox" v-if="g.type === 'select'" :title="t('settings.cgIncludeDirect')">
                <input v-model="g.includeDirect" type="checkbox" />
                <span class="box" />
                <span>{{ t("settings.cgIncludeDirect") }}</span>
              </label>
              <label class="checkbox" :title="t('settings.cgHidden')">
                <input v-model="g.hidden" type="checkbox" />
                <span class="box" />
                <span>{{ t("settings.cgHidden") }}</span>
              </label>
              <label class="checkbox" :title="t('settings.cgEnabled')">
                <input v-model="g.enabled" type="checkbox" />
                <span class="box" />
                <span>{{ t("settings.cgEnabled") }}</span>
              </label>
              <button class="btn-icon" :aria-label="t('common.delete')" :title="t('common.delete')" @click="removeCustomGroup(i)">
                <IconTrash :size="13" />
              </button>
            </div>
            <button class="btn sm" style="margin-top: 6px" @click="addCustomGroup()">
              <IconPlus :size="13" />
              {{ t("settings.cgAdd") }}
            </button>
          </div>

          <!-- Country routing (#122): geo database country picker -->
          <div class="country-routing">
            <div class="row" style="justify-content: space-between; margin-top: 14px">
              <h3 class="sub-head">{{ t("settings.countryRouting") }}</h3>
              <span v-if="countryAssignments.size" class="badge accent">
                {{ t("settings.countryAssigned", { n: countryAssignments.size }) }}
              </span>
            </div>
            <p class="hint" style="margin: 4px 0 10px">{{ t("settings.countryDesc") }}</p>

            <div class="row" style="gap: 8px; flex-wrap: wrap; margin-bottom: 8px">
              <label class="dim small" for="country-target">{{ t("settings.countryAssignTo") }}</label>
              <select
                id="country-target"
                v-model="countryTarget"
                class="input"
                style="width: 240px"
                :aria-label="t('settings.countryAssignTo')"
              >
                <option v-for="tg in targetOptions" :key="tg" :value="tg">{{ tg }}</option>
              </select>
            </div>

            <input
              v-model="countrySearch"
              type="text"
              class="input"
              :placeholder="t('settings.countrySearch')"
              style="width: 100%; margin-bottom: 8px"
              :aria-label="t('settings.countrySearch')"
            />

            <div class="country-grid" role="group" :aria-label="t('settings.countryRouting')">
              <button
                v-for="c in filteredCountries"
                :key="c.code"
                class="country-chip"
                :class="{ assigned: countryAssignments.has(c.code) }"
                :aria-pressed="countryAssignments.has(c.code)"
                :title="`${countryName(c)} (${c.code}) → ${countryAssignments.get(c.code) ?? ''}`"
                @click="toggleCountry(c.code)"
              >
                <span class="flag">{{ c.flag }}</span>
                <span class="cname">{{ countryName(c) }}</span>
                <span v-if="countryAssignments.has(c.code)" class="cbadge">{{ shortTarget(countryAssignments.get(c.code)) }}</span>
              </button>
            </div>

            <!-- assigned summary: one removable row per country -->
            <div v-if="countryAssignments.size" class="assigned-countries">
              <span
                v-for="[code, target] in countryAssignments"
                :key="code"
                class="assigned-row"
              >
                <span class="dim mono">{{ code }}</span>
                <span class="arrow">→</span>
                <span class="mono">{{ target }}</span>
                <button
                  class="btn-icon"
                  :aria-label="t('common.delete')"
                  :title="t('common.delete')"
                  @click="removeCountry(code)"
                >
                  <IconTrash :size="12" />
                </button>
              </span>
            </div>

            <p class="hint" style="margin: 8px 0 0">{{ t("settings.countryHint") }}</p>
          </div>
        </div>
      </section>

      <!-- Rule scripts (#17): JS snippets compiled to rule lines -->
      <section class="panel">
        <button class="section-head" :aria-expanded="open.scripts" @click="open.scripts = !open.scripts">
          <IconChevron :size="14" class="chev" :class="{ open: open.scripts }" />
          {{ t("settings.secScripts") }}
          <span v-if="form?.ruleScripts?.length" class="badge accent">{{ form.ruleScripts.length }}</span>
        </button>
        <div v-if="open.scripts" style="margin-top: 12px">
          <p class="hint" style="margin: 0 0 10px">{{ t("settings.scriptsDesc") }}</p>

          <!-- editor card -->
          <div v-if="scriptEditing" class="mono-editor" style="border: 1px solid var(--border); border-radius: 8px; padding: 10px; margin-bottom: 12px">
            <div class="row" style="gap: 8px; margin-bottom: 8px">
              <input
                v-model="scriptDraft.name"
                class="input"
                style="flex: 1"
                :placeholder="t('settings.scriptsName')"
                :aria-label="t('settings.scriptsName')"
              />
              <label class="checkbox" style="margin: 0">
                <input v-model="scriptDraft.enabled" type="checkbox" />
                <span class="box" />
                <span>{{ t("settings.scriptsEnabled") }}</span>
              </label>
            </div>
            <textarea
              v-model="scriptDraft.source"
              class="mono"
              rows="10"
              spellcheck="false"
              style="width: 100%; resize: vertical"
              :aria-label="t('settings.scriptsSource')"
            />
            <div v-if="scriptError" class="error-text" style="white-space: pre-wrap; margin-top: 8px">
              {{ scriptError }}
            </div>
            <div v-if="scriptPreview.length" class="mono small dim" style="margin-top: 8px">
              <div style="margin-bottom: 4px">{{ t("settings.scriptsPreviewTitle") }} ({{ scriptPreview.length }})</div>
              <div v-for="(r, i) in scriptPreview" :key="i" style="white-space: pre-wrap">{{ r }}</div>
            </div>
            <div class="row" style="gap: 8px; margin-top: 10px">
              <button class="btn sm" :disabled="scriptBusy || !scriptDraft.source.trim()" @click="validateScript">
                <span v-if="scriptBusy" class="spinner" style="width: 12px; height: 12px" />
                {{ t("settings.scriptsValidate") }}
              </button>
              <button class="btn sm" :disabled="scriptBusy || !scriptDraft.name.trim() || !scriptDraft.source.trim()" @click="saveRuleScript">
                <IconCheck :size="13" />
                {{ t("common.save") }}
              </button>
              <button class="btn sm ghost" :disabled="scriptBusy" @click="scriptEditing = false">
                {{ t("common.cancel") }}
              </button>
            </div>
          </div>

          <div v-if="!form?.ruleScripts?.length && !scriptEditing" class="dim" style="padding: 6px 0 10px">
            {{ t("settings.scriptsEmpty") }}
          </div>

          <div v-for="sc in form?.ruleScripts ?? []" :key="sc.id" class="row" style="gap: 8px; margin-bottom: 6px">
            <span class="mono small" style="flex: 1; min-width: 0; overflow: hidden; text-overflow: ellipsis" :title="sc.name">
              {{ sc.name }}
            </span>
            <span v-if="sc.preview?.length" class="dim small">{{ t("settings.scriptsRulesN", { n: sc.preview.length }) }}</span>
            <label class="checkbox" style="margin: 0" :title="t('settings.scriptsEnabled')">
              <input type="checkbox" :checked="sc.enabled" :disabled="scriptBusy" @change="toggleRuleScript(sc)" />
              <span class="box" />
            </label>
            <button class="btn-icon" :aria-label="t('common.edit')" :title="t('common.edit')" @click="editScript(sc)">
              <IconEdit :size="13" />
            </button>
            <button class="btn-icon" :aria-label="t('common.delete')" :title="t('common.delete')" :disabled="scriptBusy" @click="removeRuleScript(sc.id)">
              <IconTrash :size="13" />
            </button>
          </div>

          <div class="row" style="gap: 8px; margin-top: 10px">
            <button class="btn sm" @click="newScript()">
              <IconPlus :size="13" />
              {{ t("settings.scriptsAdd") }}
            </button>
          </div>
          <p class="hint" style="margin: 10px 0 0">{{ t("settings.scriptsHint") }}</p>
        </div>
      </section>

      <!-- Proxy chains (#107) -->
      <section class="panel">
        <button class="section-head" :aria-expanded="open.chains" @click="open.chains = !open.chains">
          <IconChevron :size="14" class="chev" :class="{ open: open.chains }" />
          {{ t("settings.secChains") }}
          <span v-if="form?.proxyChains?.length" class="badge accent">{{ form.proxyChains.length }}</span>
        </button>
        <div v-if="open.chains" style="margin-top: 12px">
          <p class="hint" style="margin: 0 0 10px">{{ t("settings.chainsDesc") }}</p>

          <div v-if="!form?.proxyChains?.length" class="dim" style="padding: 6px 0 10px">
            {{ t("settings.chainsEmpty") }}
          </div>

          <div v-for="c in form?.proxyChains ?? []" :key="c.id" class="row" style="gap: 8px; margin-bottom: 6px">
            <span class="mono small" style="flex: 1; min-width: 0; overflow: hidden; text-overflow: ellipsis" :title="c.node">
              {{ c.node }}
            </span>
            <span class="dim small">{{ t("settings.chainsVia") }}</span>
            <span class="mono small" style="flex: 1; min-width: 0; overflow: hidden; text-overflow: ellipsis" :title="c.via">
              {{ c.via }}
            </span>
            <button class="btn-icon" :aria-label="t('common.delete')" :title="t('common.delete')" :disabled="chainBusy" @click="removeChain(c.id)">
              <IconTrash :size="13" />
            </button>
          </div>
        </div>
      </section>

      <!-- Maintenance: backup & restore + UWP exemption (#103/#105) -->
      <section class="panel">
        <button class="section-head" :aria-expanded="open.maintenance" @click="open.maintenance = !open.maintenance">
          <IconChevron :size="14" class="chev" :class="{ open: open.maintenance }" />
          {{ t("settings.secMaintenance") }}
        </button>
        <div v-if="open.maintenance" style="margin-top: 12px" class="form-grid">
          <div class="field span-all">
            <label>{{ t("settings.backupLabel") }}</label>
            <div class="row" style="gap: 8px">
              <button class="btn sm" :disabled="backupBusy" @click="exportBackup()">
                <span v-if="backupBusy" class="spinner" style="width: 12px; height: 12px" />
                <IconDownload v-else :size="13" />
                {{ t("settings.backupExport") }}
              </button>
              <button class="btn sm" :disabled="restoreBusy" @click="restoreBackup()">
                <span v-if="restoreBusy" class="spinner" style="width: 12px; height: 12px" />
                <IconUpload v-else :size="13" />
                {{ t("settings.backupRestore") }}
              </button>
            </div>
            <span class="hint">{{ t("settings.backupHint") }}</span>
          </div>
          <div class="field span-all">
            <label>{{ t("settings.nrbackupLabel") }}</label>
            <div class="row" style="gap: 8px">
              <button class="btn sm" :disabled="nrExportBusy" @click="exportNrBackup()">
                <span v-if="nrExportBusy" class="spinner" style="width: 12px; height: 12px" />
                <IconDownload v-else :size="13" />
                {{ t("settings.nrbackupExport") }}
              </button>
              <button class="btn sm" :disabled="nrImportBusy" @click="importNrBackup()">
                <span v-if="nrImportBusy" class="spinner" style="width: 12px; height: 12px" />
                <IconUpload v-else :size="13" />
                {{ t("settings.nrbackupImport") }}
              </button>
              <button class="btn sm" @click="openBackupsFolder()">
                <IconFolder :size="13" />
                {{ t("settings.nrbackupReveal") }}
              </button>
            </div>
            <span class="hint">{{ t("settings.nrbackupHint") }}</span>
          </div>
          <div class="field span-all">
            <label>{{ t("settings.uwpLabel") }}</label>
            <button class="btn sm" :disabled="uwpBusy" @click="exemptUWP()">
              <span v-if="uwpBusy" class="spinner" style="width: 12px; height: 12px" />
              <IconShield v-else :size="13" />
              {{ t("settings.uwpExempt") }}
            </button>
            <span class="hint">{{ t("settings.uwpExemptHint") }}</span>
          </div>
        </div>
      </section>

      <!-- Schedule-based routing (#119) -->
      <section class="panel">
        <button class="section-head" :aria-expanded="open.schedule" @click="open.schedule = !open.schedule">
          <IconChevron :size="14" class="chev" :class="{ open: open.schedule }" />
          {{ t("settings.secSchedule") }}
          <span v-if="form.schedule?.length" class="badge accent">{{ form.schedule.length }}</span>
        </button>
        <div v-if="open.schedule" style="margin-top: 12px">
          <p class="hint" style="margin: 0 0 10px">{{ t("settings.scheduleHint") }}</p>
          <div v-if="!form.schedule?.length" class="dim" style="padding: 6px 0 10px">{{ t("settings.scheduleEmpty") }}</div>
          <div v-for="(r, i) in form.schedule" :key="r.id ?? i" class="row" style="gap: 6px; margin-bottom: 8px; flex-wrap: wrap; align-items: center; padding: 8px; border: 1px solid var(--border); border-radius: 8px">
            <input v-model="r.name" class="input" style="width: 160px" :placeholder="t('settings.schedName')" :aria-label="t('settings.schedName')" />
            <label class="checkbox" :title="t('settings.schedEnabled')">
              <input v-model="r.enabled" type="checkbox" />
              <span class="box" />
              <span>{{ t("settings.schedEnabled") }}</span>
            </label>
            <select v-model="r.action" class="input" style="width: 160px" :aria-label="t('settings.schedAction')">
              <option value="set-mode">{{ t("settings.schedActSetMode") }}</option>
              <option value="switch-profile">{{ t("settings.schedActSwitchProfile") }}</option>
            </select>
            <select v-if="r.action === 'set-mode'" v-model="r.mode" class="input" style="width: 120px" :aria-label="t('settings.schedMode')">
              <option value="rule">rule</option>
              <option value="global">global</option>
              <option value="direct">direct</option>
            </select>
            <select v-else v-model="r.profileId" class="input" style="width: 180px" :aria-label="t('settings.schedProfile')">
              <option v-for="p in store.profiles" :key="p.id" :value="p.id">{{ p.name }}</option>
            </select>
            <div v-for="(w, wi) in r.windows" :key="wi" class="row" style="gap: 4px; align-items: center; flex-wrap: wrap; width: 100%; padding-left: 4px">
              <button
                v-for="(d, di) in DAYS"
                :key="d"
                class="btn sm"
                :class="{ 'badge accent': w.days?.includes(di) }"
                style="min-width: 30px; padding: 2px 6px"
                @click="toggleScheduleDay(r, wi, di)"
              >
                {{ d }}
              </button>
              <input v-model="w.from" type="time" class="input" style="width: 110px" :aria-label="t('settings.schedFrom')" />
              <span class="dim">→</span>
              <input v-model="w.to" type="time" class="input" style="width: 110px" :aria-label="t('settings.schedTo')" />
              <button v-if="(r.windows?.length ?? 0) > 1" class="btn-icon" :aria-label="t('common.delete')" @click="removeScheduleWindow(r, wi)">
                <IconTrash :size="13" />
              </button>
            </div>
            <div class="row" style="gap: 8px; width: 100%">
              <button class="btn sm" @click="addScheduleWindow(r)">
                <IconPlus :size="13" />
                {{ t("settings.schedAddWindow") }}
              </button>
              <button class="btn sm" @click="removeScheduleRule(i)">
                <IconTrash :size="13" />
                {{ t("common.delete") }}
              </button>
            </div>
          </div>
          <button class="btn sm" @click="addScheduleRule()">
            <IconPlus :size="13" />
            {{ t("settings.scheduleAdd") }}
          </button>
        </div>
      </section>

      <!-- Desktop integration (#153 hotkeys / #172 URL schemes) -->
      <section class="panel">
        <button class="section-head" :aria-expanded="open.integration" @click="open.integration = !open.integration">
          <IconChevron :size="14" class="chev" :class="{ open: open.integration }" />
          {{ t("settings.secIntegration") }}
        </button>
        <div v-if="open.integration" style="margin-top: 12px" class="form-grid">
          <p class="hint span-all" style="margin: 0">{{ t("settings.hotkeysHint") }}</p>
          <label class="checkbox span-all">
            <input v-model="form.hotkeys.enable" type="checkbox" />
            <span class="box" />
            <span>{{ t("settings.hotkeysEnable") }}</span>
          </label>
          <template v-if="form.hotkeys.enable">
            <div class="field">
              <label for="hk-proxy">{{ t("settings.hkToggleProxy") }}</label>
              <input id="hk-proxy" v-model="form.hotkeys.toggleProxy" class="input mono" placeholder="ctrl+alt+p" />
            </div>
            <div class="field">
              <label for="hk-tun">{{ t("settings.hkToggleTun") }}</label>
              <input id="hk-tun" v-model="form.hotkeys.toggleTun" class="input mono" placeholder="ctrl+alt+t" />
            </div>
            <div class="field">
              <label for="hk-show">{{ t("settings.hkShowHide") }}</label>
              <input id="hk-show" v-model="form.hotkeys.showHide" class="input mono" placeholder="ctrl+alt+n" />
            </div>
            <div class="field">
              <label for="hk-mode">{{ t("settings.hkCycleMode") }}</label>
              <input id="hk-mode" v-model="form.hotkeys.cycleMode" class="input mono" placeholder="ctrl+alt+m" />
            </div>
          </template>
          <label class="checkbox span-all" style="margin-top: 8px">
            <input v-model="form.urlScheme.clashInstallOptIn" type="checkbox" />
            <span class="box" />
            <span>{{ t("settings.urlSchemeClash") }}</span>
          </label>
          <p class="hint span-all" style="margin: 0">{{ t("settings.urlSchemeHint") }}</p>
        </div>
      </section>

      <!-- Per-profile enhancement chain (#114) -->
      <section class="panel">
        <button class="section-head" :aria-expanded="open.enhance" @click="open.enhance = !open.enhance">
          <IconChevron :size="14" class="chev" :class="{ open: open.enhance }" />
          {{ t("settings.secEnhance") }}
        </button>
        <div v-if="open.enhance" style="margin-top: 12px">
          <p class="hint" style="margin: 0 0 10px">{{ t("settings.enhanceHint") }}</p>
          <div class="row" style="gap: 8px; margin-bottom: 8px; flex-wrap: wrap">
            <select v-model="enhanceProfileId" class="input" style="min-width: 220px" @change="loadEnhance()">
              <option value="" disabled>{{ t("settings.enhanceProfile") }}</option>
              <option v-for="p in store.profiles" :key="p.id" :value="p.id">{{ p.name }}</option>
            </select>
            <button class="btn sm" :disabled="!enhanceProfileId || enhanceBusy" @click="saveEnhance()">
              {{ t("settings.enhanceSave") }}
            </button>
          </div>
          <textarea
            v-model="enhanceDoc"
            class="mono"
            rows="12"
            style="width: 100%"
            :placeholder="enhancePlaceholder"
          />
          <p class="hint" style="margin: 8px 0 0">
            {{ t("settings.enhanceDocHint") }}
            <code>prepend-rules / append-rules / prepend-proxies / append-proxies / prepend-proxy-groups / append-proxy-groups</code>
          </p>
        </div>
      </section>

      <!-- Application updates (#13) -->
      <section class="panel">
        <button class="section-head" :aria-expanded="open.updates" @click="open.updates = !open.updates">
          <IconChevron :size="14" class="chev" :class="{ open: open.updates }" />
          {{ t("settings.secUpdates") }}
        </button>
        <div v-if="open.updates" style="margin-top: 12px">
          <div class="form-grid">
            <label class="checkbox">
              <input v-model="form.updates.autoCheck" type="checkbox" />
              <span class="box" />
              <span>{{ t("update.autoCheck") }}</span>
            </label>
            <label class="checkbox">
              <input v-model="form.updates.includePrerelease" type="checkbox" />
              <span class="box" />
              <span>{{ t("update.includePrerelease") }}</span>
            </label>
          </div>

          <div class="kv" style="margin-top: 10px">
            <span class="k">{{ t("about.version") }}</span>
            <span class="v mono">{{ upd?.current ?? store.appInfo?.version ?? "—" }}</span>
            <span class="k">{{ t("about.latest") }}</span>
            <span class="v mono">
              <template v-if="upd?.latest">
                <span v-if="upd.state === 'available'" class="badge warn">{{ upd.latest }}</span>
                <span v-else>{{ upd.latest }}</span>
              </template>
              <template v-else>—</template>
            </span>
            <span class="k">{{ t("update.status") }}</span>
            <span class="v">
              <span v-if="upd?.state === 'none'" class="badge success"><IconCheck :size="11" /> {{ t("update.upToDate") }}</span>
              <span v-else-if="upd?.state === 'error'" class="badge warn"><IconWarn :size="11" /> {{ upd.detail || t("update.checkFailed") }}</span>
              <span v-else-if="upd?.state === 'restarting'" class="badge warn">{{ t("update.restarting") }}</span>
              <span v-else class="dim">{{ t(`update.state.${upd?.state ?? "idle"}`) }}</span>
            </span>
          </div>

          <div v-if="upd?.state === 'downloading'" style="margin-top: 10px">
            <div class="row" style="justify-content: space-between; margin-bottom: 5px">
              <span class="dim small">{{ upd.detail }}</span>
              <span class="dim small mono">{{ Math.round(upd.percent) }}%</span>
            </div>
            <div class="progress">
              <div class="bar" :style="{ width: `${Math.min(100, Math.max(2, upd.percent))}%` }" />
            </div>
          </div>

          <!-- Issue #41: installing stage with indeterminate bar -->
          <div v-else-if="upd?.state === 'restarting'" style="margin-top: 10px">
            <div class="row" style="margin-bottom: 5px; gap: 8px">
              <span class="spinner" style="border-top-color: var(--accent)" />
              <span class="dim small">{{ upd.detail || t("update.restarting") }}</span>
            </div>
            <div class="progress indeterminate">
              <div class="bar" style="width: 40%" />
            </div>
          </div>

          <div v-if="upd?.state === 'ready' && upd.unverified" class="error-box" style="margin-top: 10px">
            <IconWarn :size="15" />
            <span>{{ t("update.unverified") }}</span>
          </div>

          <div v-if="!upd?.installed && upd?.state === 'available'" class="error-box" style="margin-top: 10px">
            <IconWarn :size="15" />
            <span>{{ t("update.portableHint") }}</span>
          </div>

          <div class="row" style="margin-top: 12px; flex-wrap: wrap">
            <button class="btn sm" :disabled="updBusy" @click="checkAppUpdate()">
              <span v-if="upd?.state === 'checking'" class="spinner" style="width: 11px; height: 11px" />
              <IconRefresh v-else :size="12" />
              {{ t("update.checkNow") }}
            </button>
            <button v-if="upd?.state === 'available'" class="btn sm primary" :disabled="updBusy" @click="downloadAppUpdate()">
              <IconDownload :size="12" />
              {{ t("update.download") }}
            </button>
            <button v-if="upd?.state === 'ready'" class="btn sm primary" :disabled="updBusy" @click="installAppUpdate()">
              <IconDownload :size="12" />
              {{ t("update.installRestart") }}
            </button>
            <button v-if="upd?.latest" class="btn sm" @click="openUpdateNotes()">
              <IconExternal :size="12" />
              {{ t("update.releaseNotes") }}
            </button>
          </div>
        </div>
      </section>

      <!-- Problem reporting (#36) -->
      <section class="panel">
        <button class="section-head" :aria-expanded="open.reporting" @click="toggleReporting(!open.reporting)">
          <IconChevron :size="14" class="chev" :class="{ open: open.reporting }" />
          {{ t("settings.secReporting") }}
        </button>
        <div v-if="open.reporting" style="margin-top: 12px">
          <p class="dim small" style="margin-bottom: 10px">{{ t("reporting.desc") }}</p>

          <div class="form-grid">
            <label class="checkbox">
              <input v-model="form.reporting.enable" type="checkbox" />
              <span class="box" />
              <span>{{ t("reporting.enable") }}</span>
            </label>
          </div>

          <div class="form-grid" style="margin-top: 10px">
            <label class="field">
              <span class="label">{{ t("reporting.token") }}</span>
              <input
                v-model="form.reporting.githubToken"
                type="password"
                :placeholder="t('reporting.tokenPlaceholder')"
                autocomplete="off"
                spellcheck="false"
                class="mono"
              />
            </label>
          </div>
          <div class="row" style="margin-top: 6px; align-items: center; flex-wrap: wrap">
            <span class="dim small">{{ t("reporting.tokenHelp") }}</span>
            <button class="btn sm" @click="Sys.OpenURL(tokenHelpURL)">
              <IconExternal :size="12" />
              {{ t("reporting.createToken") }}
            </button>
          </div>

          <div v-if="pending.length === 0" class="dim small" style="margin-top: 12px">
            {{ t("reporting.pendingEmpty") }}
          </div>
          <div v-else style="margin-top: 12px">
            <div class="row" style="justify-content: space-between">
              <strong class="small">{{ t("reporting.pending") }} ({{ pending.length }})</strong>
              <button class="btn sm" :disabled="reportBusy" @click="sendAllReports()">
                <IconRefresh :size="12" />
                {{ t("reporting.sendAll") }}
              </button>
            </div>
            <div v-for="p in pending" :key="p.id" class="row" style="justify-content: space-between; border-top: 1px solid var(--border); padding-top: 8px; margin-top: 8px">
              <div style="min-width: 0">
                <div class="small"><span class="badge warn">{{ p.type }}</span> {{ p.detail }}</div>
                <div class="dim" style="font-size: 11px">v{{ p.version }} · {{ p.time }} · sig {{ p.signature }}</div>
              </div>
              <div class="row" style="flex-shrink: 0">
                <button class="btn sm primary" :disabled="reportBusy" @click="sendOne(p.id)">{{ t("reporting.send") }}</button>
                <button class="btn sm" @click="deleteOne(p.id)">{{ t("reporting.delete") }}</button>
              </div>
            </div>
          </div>

          <div class="row" style="margin-top: 14px; flex-wrap: wrap">
            <button class="btn sm" :disabled="reportBusy" @click="sendTestReport()">
              <span v-if="reportBusy" class="spinner" style="width: 11px; height: 11px" />
              <IconRefresh v-else :size="12" />
              {{ reportBusy ? t("reporting.testing") : t("reporting.test") }}
            </button>
            <button class="btn sm" @click="openReportsFolder()">
              <IconFolder :size="12" />
              {{ t("reporting.openFolder") }}
            </button>
          </div>
        </div>
      </section>

      <!-- portable mode (#18) -->
      <div class="panel" data-testid="portable-panel">
        <div class="row" style="align-items: flex-start">
          <div style="flex: 1; min-width: 0">
            <div class="label">{{ t("settings.portable.title") }}</div>
            <div v-if="portable?.portable" class="small" style="margin-top: 4px">
              <span class="badge ok">{{ t("settings.portable.title") }}</span>
              {{ t("settings.portable.active", { dir: portable.dataDir }) }}
            </div>
            <div v-else class="small dim" style="margin-top: 4px">{{ t("settings.portable.standard") }}</div>
            <div
              v-if="portable?.portable && portable?.legacyPresent && !portable?.imported"
              class="small"
              style="margin-top: 10px"
            >
              <IconWarn :size="12" style="vertical-align: -2px" />
              {{ t("settings.portable.importBanner", { dir: portable?.legacyDir }) }}
            </div>
            <div v-if="portable?.imported" class="small" style="margin-top: 10px">
              <IconCheck :size="12" style="vertical-align: -2px" />
              {{ t("settings.portable.imported") }}
            </div>
          </div>
          <button
            v-if="portable?.portable && portable?.legacyPresent && !portable?.imported"
            class="btn sm primary"
            :disabled="importing"
            @click="importLegacy()"
          >
            <span v-if="importing" class="spinner" style="width: 11px; height: 11px" />
            {{ importing ? t("settings.portable.importing") : t("settings.portable.import") }}
          </button>
        </div>
      </div>

      <!-- folders -->
      <div class="panel">
        <div class="row">
          <button class="btn" @click="openFolder('config')">
            <IconFolder :size="14" />
            {{ t("settings.openConfig") }}
          </button>
          <button class="btn" @click="openFolder('core')">
            <IconFolder :size="14" />
            {{ t("settings.openCore") }}
          </button>
          <button class="btn" @click="openFolder('logs')">
            <IconFolder :size="14" />
            {{ t("settings.openLogs") }}
          </button>
        </div>
      </div>

      <!-- factory reset (owner order 2026-12-21) -->
      <div class="panel" data-testid="factory-reset-panel">
        <div class="row" style="align-items: flex-start">
          <div style="flex: 1; min-width: 0">
            <div class="label">{{ t("settings.resetTitle") }}</div>
            <div class="small dim" style="margin-top: 4px">{{ t("settings.resetDesc") }}</div>
          </div>
          <button class="btn sm danger" :disabled="resetting" @click="factoryReset()">
            <IconTrash :size="13" />
            <span v-if="resetting" class="spinner" style="width: 11px; height: 11px" />
            {{ t("settings.resetBtn") }}
          </button>
        </div>
      </div>
    </template>
  </div>
</template>
