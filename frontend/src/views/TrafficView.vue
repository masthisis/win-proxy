<script setup lang="ts">
/**
 * Traffic view (compact layout, #123 Stitch design): Connections, Rules and
 * Live Logs merge under one tab with the design's segmented switcher and the
 * totals + Close-all strip. The desktop layout keeps the dedicated
 * Connections / Rules / Logs views — this wrapper is additive, not a
 * replacement.
 */
import { computed, ref } from "vue";
import Connections from "./Connections.vue";
import Rules from "./Rules.vue";
import Logs from "./Logs.vue";
import { store } from "../store";
import { t } from "../lib/i18n";
import { fmtBytes } from "../lib/format";
import * as Proxy from "../../bindings/github.com/neurorift/neurorift/proxyservice.js";
import { toast, errMsg } from "../lib/toast";
import { askConfirm } from "../lib/confirm";

const tab = ref<"conn" | "rules" | "logs">("conn");
const closing = ref(false);

const connCount = computed(() => store.connections?.items?.length ?? 0);

async function closeAll(): Promise<void> {
  if (closing.value || connCount.value === 0) return;
  const ok = await askConfirm({
    title: t("conn.confirmCloseAllTitle"),
    body: t("conn.confirmCloseAllBody", { n: connCount.value }),
    confirmLabel: t("conn.closeAll"),
    danger: true,
  });
  if (!ok) return;
  closing.value = true;
  try {
    await Proxy.CloseAllConnections();
  } catch (e) {
    toast.error(errMsg(e));
  } finally {
    closing.value = false;
  }
}
</script>

<template>
  <div class="view traffic-tabs">
    <!-- Segmented view switcher: Connections | Rules | Live Logs -->
    <div class="seg" role="tablist" :aria-label="t('traffic.views')">
      <button role="tab" :class="{ active: tab === 'conn' }" :aria-selected="tab === 'conn'" @click="tab = 'conn'">
        {{ t("traffic.connections") }} ({{ connCount }})
      </button>
      <button role="tab" :class="{ active: tab === 'rules' }" :aria-selected="tab === 'rules'" @click="tab = 'rules'">
        {{ t("traffic.rules") }}
      </button>
      <button role="tab" :class="{ active: tab === 'logs' }" :aria-selected="tab === 'logs'" @click="tab = 'logs'">
        {{ t("traffic.liveLogs") }}
      </button>
    </div>

    <!-- Totals + close-all strip (connections panel only) -->
    <div v-if="tab === 'conn'" class="conn-totals">
      <span class="totals">
        <span class="down">↓ {{ fmtBytes(store.connections?.downloadTotal) }}</span>
        ·
        <span class="up">↑ {{ fmtBytes(store.connections?.uploadTotal) }}</span>
      </span>
      <button class="btn sm" :disabled="closing || connCount === 0" @click="closeAll()">
        {{ t("traffic.closeAll") }}
      </button>
    </div>

    <Connections v-show="tab === 'conn'" />
    <Rules v-show="tab === 'rules'" />
    <Logs v-show="tab === 'logs'" />
  </div>
</template>
