<script setup lang="ts">
import { onMounted, onUnmounted, ref } from "vue";
import { api, libraries, report } from "./store";

interface Access {
  id: string;
  name: string;
  libraries: { id: string; name: string; path: string }[];
}
const endpoint = "refresh-keys";
const paths = ref<Record<string, string>>({});
const keys = ref<Access[]>([]);
const name = ref("MoviePilot");
const selected = ref<string[]>([]);
const secret = ref("");
const message = ref("");
const busy = ref(false);
const field = ref<HTMLInputElement>();

function close() {
  secret.value = "";
  message.value = "";
}
onUnmounted(close);
onMounted(async () => {
  try {
    keys.value = (await api<{ items: Access[] }>(endpoint)).items;
  } catch (error) {
    report(error);
  }
});
async function create() {
  if (busy.value || !selected.value.length) return;
  busy.value = true;
  try {
    const { token, ...access } = await api<Access & { token: string }>(
      endpoint,
      "POST",
      {
        name: name.value.trim(),
        libraries: selected.value.map((id) => ({ id, path: paths.value[id] })),
      },
    );
    keys.value.push(access);
    secret.value = token;
    selected.value = [];
  } catch (error) {
    report(error);
  } finally {
    busy.value = false;
  }
}
async function copy() {
  try {
    await navigator.clipboard.writeText(secret.value);
    message.value = "已复制";
  } catch {
    field.value?.select();
    message.value = "请手动复制选中的密钥";
  }
}
async function revoke(access: Access) {
  if (busy.value || !confirm(`撤销「${access.name}」的接入密钥？`)) return;
  busy.value = true;
  try {
    await api(`${endpoint}/${access.id}`, "DELETE");
    keys.value = keys.value.filter((item) => item.id !== access.id);
  } catch (error) {
    report(error);
  } finally {
    busy.value = false;
  }
}
</script>

<template>
  <section class="panel">
    <h2>MoviePilot 自动入库</h2>
    <p>
      在 MoviePilot 添加 Emby 媒体服务器，填入 Kino 根地址、用户名 MoviePilot
      和下方生成的 API Key。
    </p>
    <div v-if="secret">
      <label
        >API Key 只显示一次，关闭前请复制
        <input ref="field" readonly :value="secret" @focus="field?.select()" />
      </label>
      <button class="primary" @click="copy">复制密钥</button>
      <button @click="close">关闭</button>
      <span role="status">{{ message }}</span>
    </div>
    <form v-else-if="libraries.length" @submit.prevent="create">
      <label>密钥名称<input v-model="name" maxlength="80" required /></label>
      <p>允许 MoviePilot 刷新的媒体库</p>
      <div class="fields">
        <div v-for="lib in libraries" :key="lib.id">
          <label>
            <input
              type="checkbox"
              v-model="selected"
              :value="lib.id"
              @change="
                paths[lib.id] ??=
                  lib.rootPath
                    ?.replace(/^\/media\/movies(?=\/|$)/, '/media/movie')
                    .replace(/^\/media\/series(?=\/|$)/, '/media/tvshow') || ''
              "
            />
            {{ lib.name }}
          </label>
          <label v-if="selected.includes(lib.id)"
            >MoviePilot 中的目录
            <input v-model.trim="paths[lib.id]" required pattern="/.*" />
          </label>
        </div>
      </div>
      <button
        class="primary"
        :disabled="busy || !selected.length || !name.trim()"
      >
        生成 API Key
      </button>
    </form>
    <p v-else>先添加媒体库，再生成密钥。</p>
    <div v-for="access in keys" :key="access.id" class="row">
      <p>
        {{ access.name }} ·
        {{
          access.libraries
            .map((lib) => `${lib.name} (${lib.path})`)
            .join("、") || "无可用媒体库"
        }}
      </p>
      <button :disabled="busy || !!secret" @click="revoke(access)">撤销</button>
    </div>
  </section>
</template>
