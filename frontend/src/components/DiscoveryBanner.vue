<script setup lang="ts">
/** Persistent suggestion for proxies found on the local network (#181). */
import { computed } from "vue";
import { store } from "../store";
import { t } from "../lib/i18n";
import DiscoveryItem from "./DiscoveryItem.vue";

// The Profiles view lists every found proxy itself.
const suggestions = computed(() =>
  store.currentView === "profiles" ? [] : (store.discovery?.proxies ?? []).filter((p) => p.suggest).slice(0, 3),
);
</script>

<template>
  <section v-if="suggestions.length" class="panel discovery-banner" role="status">
    <h2>{{ t("discovery.title") }}</h2>
    <DiscoveryItem v-for="p in suggestions" :key="p.id" :proxy="p" dismissible />
  </section>
</template>

<style scoped>
.discovery-banner {
  max-width: 1180px;
  margin: 0 auto 14px;
  border-color: color-mix(in srgb, var(--accent) 45%, transparent);
}
.discovery-banner h2 {
  margin-bottom: 8px;
}
</style>
