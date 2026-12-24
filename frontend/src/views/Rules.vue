<script setup lang="ts">
/**
 * Rules: live routing-rule table straight from the core's GET /rules
 * (issue #204). Shows what the core actually loaded, in order, with the
 * optional hit counters it tracks for wrapped rules. Auto-refresh pauses
 * while the window is hidden (same discipline as the #76 sampling pause).
 */
import { computed, onBeforeUnmount, onMounted, ref } from "vue";
import * as Proxy from "../../bindings/github.com/neurorift/neurorift/proxyservice.js";
import type { Rule } from "../../bindings/github.com/neurorift/neurorift/internal/engine/models.js";
import { store } from "../store";
import { t } from "../lib/i18n";
import { relTimeKey } from "../lib/format";
import { IconRefresh, IconShield } from "../components/Icons";

const RULES_REFRESH_MS = 5000;

const rules = ref<Rule[]>([]);
const loading = ref(false);
const failed = ref(false);
const query = ref("");
const byHits = ref(false);

let timer: number | undefined;

async function load(): Promise<void> {
  if (loading.value || document.hidden) return;
  loading.value = true;
  try {
    rules.value = (await Proxy.Rules()) ?? [];
    failed.value = false;
  } catch {
    // Core down: keep the last snapshot on screen, flag the staleness.
    failed.value = true;
  } finally {
    loading.value = false;
  }
}

onMounted(() => {
  void load();
  timer = window.setInterval(() => void load(), RULES_REFRESH_MS);
});

onBeforeUnmount(() => {
  if (timer !== undefined) window.clearInterval(timer);
});

function refresh(): void {
  void load();
}

/* ---- derived state ---- */

const q = computed(() => query.value.trim().toLowerCase());

const filtered = computed<Rule[]>(() => {
  let rows = rules.value;
  if (q.value) {
    rows = rows.filter((r) =>
      [r.type, r.payload, r.proxy].some((v) => (v ?? "").toLowerCase().includes(q.value)),
    );
  }
  if (byHits.value) {
    rows = [...rows].sort((a, b) => (b.extra?.hitCount ?? 0) - (a.extra?.hitCount ?? 0));
  }
  return rows;
});

const totalHits = computed(() =>
  rules.value.reduce((acc, r) => acc + (r.extra?.hitCount ?? 0), 0),
);

const disabledCount = computed(
  () => rules.value.filter((r) => r.extra?.disabled === true).length,
);

const hasRules = computed(() => rules.value.length > 0);

function hits(r: Rule): string {
  const n = r.extra?.hitCount;
  return typeof n === "number" && n > 0 ? n.toLocaleString() : "—";
}

function lastHit(r: Rule): string {
  const rel = relTimeKey(r.extra?.hitAt ?? null, store.now);
  return rel ? t(rel.key, rel.params) : "—";
}

function lastHitFresh(r: Rule): boolean {
  const at = r.extra?.hitAt;
  if (!at) return false;
  const ms = store.now - Date.parse(at);
  return Number.isFinite(ms) && ms >= 0 && ms < 60_000;
}
</script>

<template>
  <div class="view">
    <div class="panel">
      <div class="row" style="justify-content: space-between">
        <div class="row">
          <span class="badge" :class="{ accent: hasRules && !failed }">
            {{ failed ? t("rules.stale") : t("rules.count", { n: rules.length }) }}
          </span>
          <span class="dim small">{{ t("rules.hits", { n: totalHits.toLocaleString() }) }}</span>
          <span v-if="disabledCount > 0" class="dim small">{{ t("rules.disabled", { n: disabledCount }) }}</span>
        </div>
        <div class="row">
          <input
            v-model="query"
            class="input sm"
            type="search"
            :placeholder="t('rules.searchPlaceholder')"
            :aria-label="t('rules.searchPlaceholder')"
            style="width: 200px"
          />
          <button class="btn sm" :class="{ primary: byHits }" @click="byHits = !byHits">
            {{ t("rules.sortHits") }}
          </button>
          <button class="btn sm" :aria-label="t('rules.refresh')" :title="t('rules.refresh')" @click="refresh()">
            <IconRefresh :size="13" />
          </button>
        </div>
      </div>
    </div>

    <div v-if="hasRules" class="table-wrap" style="max-height: calc(100vh - 210px)">
      <table class="tbl">
        <thead>
          <tr>
            <th style="width: 1%">{{ t("rules.colIndex") }}</th>
            <th>{{ t("rules.colType") }}</th>
            <th>{{ t("rules.colPayload") }}</th>
            <th>{{ t("rules.colTarget") }}</th>
            <th>{{ t("rules.colHits") }}</th>
            <th>{{ t("rules.colLastHit") }}</th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="r in filtered" :key="r.index" :class="{ dim: r.extra?.disabled === true }">
            <td class="num dim" :data-label="t('rules.colIndex')">{{ r.index }}</td>
            <td :data-label="t('rules.colType')">
              <span class="mono">{{ r.type }}</span>
            </td>
            <td class="mono" :data-label="t('rules.colPayload')" style="max-width: 340px; overflow: hidden; text-overflow: ellipsis" :title="r.payload">
              {{ r.payload || "—" }}
            </td>
            <td class="dim" :data-label="t('rules.colTarget')" style="max-width: 200px; overflow: hidden; text-overflow: ellipsis" :title="r.proxy">
              {{ r.proxy || "—" }}
            </td>
            <td class="num" :data-label="t('rules.colHits')">{{ hits(r) }}</td>
            <td class="num dim" :data-label="t('rules.colLastHit')" :class="{ fresh: lastHitFresh(r) }">
              {{ lastHit(r) }}
            </td>
          </tr>
        </tbody>
      </table>
    </div>

    <div v-else class="panel">
      <div class="empty">
        <IconShield :size="30" />
        <div class="e-title">{{ t("rules.emptyTitle") }}</div>
        <div class="e-body">{{ failed ? t("rules.emptyFailed") : t("rules.emptyBody") }}</div>
      </div>
    </div>
  </div>
</template>

<style scoped>
/* Last-hit within the last minute — the rule is actively matching. */
.fresh {
  color: var(--ok, #22c55e);
}
</style>
