<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from "vue";
import { RefreshCw } from "lucide-vue-next";
import { api } from "./store";

const labels = {
  disabled: "同步未启用",
  idle: "等待同步",
  queued: "已排队",
  running: "正在同步",
  success: "同步成功",
  failed: "同步失败",
};
interface SyncStatus {
  enabled: boolean;
  state: keyof typeof labels;
  started_at: string;
  finished_at: string;
  message: string;
  version: string;
}
const status = ref<SyncStatus>();
const pending = ref(false);
const submitting = ref(false);
const error = ref("");
const active = computed(
  () => status.value?.state === "queued" || status.value?.state === "running",
);
const timestamp = computed(() => {
  const time = [status.value?.finished_at, status.value?.started_at].find(
    (value) => value && !value.startsWith("0001-"),
  );
  return time ? new Date(time).toLocaleString() : "";
});
let timer: number | undefined;
let disposed = false;
async function update(submit = false) {
  if (pending.value || disposed) return;
  window.clearTimeout(timer);
  pending.value = true;
  submitting.value = submit;
  try {
    status.value = await api<SyncStatus>("sync", submit ? "POST" : "GET");
    error.value = "";
  } catch (e) {
    error.value = e instanceof Error ? e.message : "同步服务暂时不可用";
  } finally {
    pending.value = false;
    submitting.value = false;
    if (!disposed && (error.value || status.value?.enabled)) {
      timer = window.setTimeout(
        () => update(),
        active.value || error.value ? 2000 : 15000,
      );
    }
  }
}
onMounted(() => update());
onUnmounted(() => {
  disposed = true;
  window.clearTimeout(timer);
});
</script>

<template>
  <section class="panel">
    <div class="row">
      <h2>MoviePilot 元数据同步</h2>
      <button
        class="primary"
        :disabled="pending || active || !status?.enabled || !!error"
        @click="update(true)"
      >
        <RefreshCw aria-hidden="true" />{{
          submitting ? "正在提交…" : "立即同步"
        }}
      </button>
    </div>
    <div role="status">
      <p v-if="error">{{ error }}</p>
      <p v-else-if="status">
        {{ labels[status.state] }}
        <template v-if="timestamp"> · {{ timestamp }}</template>
        <template v-if="status.version"> · 版本 {{ status.version }}</template>
      </p>
      <p v-else>正在读取同步状态…</p>
      <p v-if="!error && status?.message && status.message !== 'sync failed'">
        {{ status.message }}
      </p>
    </div>
  </section>
</template>
