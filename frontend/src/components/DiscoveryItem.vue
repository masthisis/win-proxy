<script setup lang="ts">
/** One proxy found on the local network, with its actions (#181). */
import { computed, ref } from "vue";
import * as Discovery from "../../bindings/github.com/neurorift/neurorift/discoveryservice.js";
import type { Proxy as FoundProxy } from "../../bindings/github.com/neurorift/neurorift/internal/discovery/models.js";
import { store } from "../store";
import { t } from "../lib/i18n";
import { toast, errMsg } from "../lib/toast";
import { IconBolt, IconCheck, IconPlus } from "./Icons";

const props = defineProps<{ proxy: FoundProxy; dismissible?: boolean }>();

const busy = ref<"connect" | "add" | null>(null);
const user = ref("");
const pass = ref("");

const protocols = computed(() =>
  [props.proxy.socks && "SOCKS5", props.proxy.http && "HTTP"].filter(Boolean).join(" + "),
);
const usable = computed(() => props.proxy.verified || props.proxy.needsAuth);
const blocked = computed(() => busy.value !== null || (props.proxy.needsAuth && !user.value.trim()));

/** Is anything on this computer sent to the engine right now? */
function trafficRouted(): boolean {
  const viaProxy = !!store.sysProxy?.enabled || store.proxyMode?.mode === "pac";
  return store.mode !== "direct" && (viaProxy || !!store.settings?.tun?.enable);
}

async function add(connect: boolean): Promise<void> {
  if (blocked.value) return;
  busy.value = connect ? "connect" : "add";
  try {
    const res = await Discovery.Add(props.proxy.id, user.value.trim(), pass.value, connect);
    if (!connect) toast.success(t("discovery.added", { node: res?.node ?? props.proxy.id }));
    else if (trafficRouted()) toast.success(t("discovery.connected", { id: props.proxy.id }));
    else toast.info(t("discovery.connectedIdle", { id: props.proxy.id }));
  } catch (e) {
    toast.error(errMsg(e));
  } finally {
    pass.value = "";
    busy.value = null;
  }
}

function dismiss(): void {
  Discovery.Dismiss(props.proxy.id).catch((e: unknown) => toast.error(errMsg(e)));
}
</script>

<template>
  <div class="found">
    <div class="found-info">
      <span class="mono found-id" dir="ltr">{{ proxy.id }}</span>
      <span class="dim small">
        <bdi>{{ protocols }}</bdi>
        <template v-if="proxy.verified"> · <bdi>{{ proxy.latencyMs }} ms</bdi></template>
        · {{ proxy.gateway ? t("discovery.gateway") : t("discovery.device") }}
        <template v-if="!proxy.socks"> · {{ t("discovery.tcpOnly") }}</template>
      </span>
    </div>

    <span v-if="proxy.inUse" class="badge success"><IconCheck :size="11" />{{ t("discovery.inUse") }}</span>
    <span v-else-if="!usable" class="badge warn">{{ t("discovery.noInternet") }}</span>
    <form v-else class="found-actions" @submit.prevent="add(true)">
      <template v-if="proxy.needsAuth">
        <input v-model="user" type="text" autocomplete="off" :placeholder="t('discovery.username')" :aria-label="t('discovery.username')" />
        <input v-model="pass" type="password" autocomplete="off" :placeholder="t('discovery.password')" :aria-label="t('discovery.password')" />
      </template>
      <button type="submit" class="btn sm primary" :disabled="blocked">
        <span v-if="busy === 'connect'" class="spinner" style="width: 11px; height: 11px" />
        <IconBolt v-else :size="12" />
        {{ proxy.saved ? t("discovery.connect") : t("discovery.addConnect") }}
      </button>
      <button v-if="!proxy.saved" type="button" class="btn sm" :disabled="blocked" @click="add(false)">
        <span v-if="busy === 'add'" class="spinner" style="width: 11px; height: 11px" />
        <IconPlus v-else :size="12" />
        {{ t("discovery.addOnly") }}
      </button>
      <button v-if="dismissible" type="button" class="btn sm ghost" :disabled="busy !== null" @click="dismiss">
        {{ t("discovery.dismiss") }}
      </button>
    </form>
  </div>
</template>

<style scoped>
.found {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 8px 14px;
}
.found + .found {
  margin-top: 10px;
  padding-top: 10px;
  border-top: 1px solid var(--border);
}
.found-info {
  display: flex;
  flex-direction: column;
  gap: 2px;
  min-width: 0;
}
.found-id {
  font-weight: 600;
  text-align: start;
}
.found-actions {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 6px;
}
.found-actions input {
  width: 120px;
}
</style>
