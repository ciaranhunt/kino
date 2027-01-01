<script setup lang="ts">
import { ref, onMounted } from "vue";
import { Plus, RefreshCw, Trash2 } from "lucide-vue-next";
import SyncPanel from "./SyncPanel.vue";
import MoviePilotKeys from "./MoviePilotKeys.vue";
import { api, refresh, libraries, id, error, report, type User } from "./store";
interface Scan {
  status: string;
  startedAt: string;
  finishedAt: string;
  errorSummary?: string;
  itemsCreated: number;
  itemsUpdated: number;
  itemsRemoved: number;
  filesSeen: number;
}
interface Entry {
  title: string;
  kind: string;
  relativePaths: string[];
}
const users = ref<User[]>([]),
  history = ref<Record<string, Scan[]>>({}),
  catalog = ref<Record<string, Entry[]>>({}),
  message = ref(""),
  busy = ref(false);
const name = ref(""),
  password = ref(""),
  grants = ref<string[]>([]),
  kind = ref("movies"),
  root = ref("");
const family = id === "users";
const statuses: Record<string, string> = {
  queued: "排队中",
  running: "扫描中",
  failed: "失败",
  completed: "已完成",
  cancelled: "已取消",
};
async function load() {
  if (family) users.value = (await api<{ items: User[] }>("users")).items;
  else
    await Promise.all(
      libraries.value.map(async (l) => {
        history.value[l.id] = (
          await api<{ items: Scan[] }>("libraries/" + l.id + "/scans?limit=5")
        ).items;
      }),
    );
}
onMounted(() => load().catch(report));
async function run(path: string, method: string, data?: unknown) {
  if (busy.value) return;
  busy.value = true;
  error.value = message.value = "";
  try {
    const result = await api<{ id: string }>(path, method, data);
    if (path.endsWith("/scans")) {
      message.value = "正在扫描…";
      while (true) {
        await new Promise((r) => setTimeout(r, 1200));
        const s = await api<Scan>("scans/" + result.id);
        if (!["queued", "running"].includes(s.status)) {
          message.value = statuses[s.status];
          break;
        }
      }
      catalog.value = {};
    } else {
      message.value = "已保存";
      if (method === "POST") {
        name.value = password.value = root.value = "";
        grants.value = [];
      }
    }
    await refresh();
    await load();
  } catch (e) {
    message.value = "";
    report(e);
  } finally {
    busy.value = false;
  }
}
async function entries(key: string) {
  try {
    catalog.value[key] = (
      await api<{ items: Entry[] }>("libraries/" + key + "/admin-catalog")
    ).items;
  } catch (e) {
    report(e);
  }
}
function remove(key: string) {
  if (confirm("移除此媒体库及索引？原文件将保留。"))
    run("libraries/" + key, "DELETE");
}
</script>
<template>
  <div class="settings">
    <h1>设置</h1>
    <div class="filters">
      <a href="/admin/libraries" :class="{ active: !family }">媒体库管理</a
      ><a href="/admin/users" :class="{ active: family }">家庭成员</a>
    </div>
    <p role="status">{{ message }}</p>
    <template v-if="family">
      <form
        class="panel"
        @submit.prevent="
          run('users', 'POST', { username: name, password, libraryIds: grants })
        "
      >
        <h2>添加家庭成员</h2>
        <div class="fields">
          <label>用户名<input v-model="name" required /></label
          ><label
            >密码<input
              type="password"
              autocomplete="new-password"
              required
              minlength="12"
              placeholder="至少 12 个字符"
              v-model="password"
          /></label>
        </div>
        <div class="fields">
          <label v-for="l in libraries"
            ><input type="checkbox" v-model="grants" :value="l.id" />{{
              l.name
            }}</label
          >
        </div>
        <button class="primary" :disabled="busy"><Plus />创建账号</button>
      </form>
      <section class="panel" v-for="u in users" :key="u.id">
        <h2>{{ u.username }}</h2>
        <p v-if="u.role === 'administrator'">管理员 · 全部媒体库</p>
        <template v-else
          ><label><input type="checkbox" v-model="u.enabled" />启用账号</label>
          <div class="fields">
            <label v-for="l in libraries"
              ><input type="checkbox" v-model="u.libraryIds" :value="l.id" />{{
                l.name
              }}</label
            >
          </div>
          <button
            :disabled="busy"
            @click="
              run('users/' + u.id, 'PATCH', {
                enabled: u.enabled,
                libraryIds: u.libraryIds,
              })
            "
          >
            保存权限和状态
          </button></template
        >
      </section>
    </template>
    <template v-else>
      <SyncPanel />
      <MoviePilotKeys />
      <form
        class="panel"
        @submit.prevent="
          run('libraries', 'POST', { name, type: kind, rootPath: root })
        "
      >
        <h2>添加媒体库</h2>
        <div class="fields">
          <label>名称<input required v-model="name" /></label
          ><label
            >类型<select v-model="kind">
              <option value="movies">电影</option>
              <option value="series">剧集</option>
            </select></label
          ><label
            >容器内目录<input
              required
              placeholder="/media/movies"
              v-model="root"
          /></label>
        </div>
        <button class="primary" :disabled="busy"><Plus />添加媒体库</button>
      </form>
      <section class="panel" v-for="l in libraries" :key="l.id">
        <div class="row">
          <h2>{{ l.name }}</h2>
          <div>
            <button
              :disabled="busy"
              @click="run('libraries/' + l.id + '/scans', 'POST')"
            >
              <RefreshCw />扫描
            </button>
            <button
              aria-label="移除媒体库"
              :disabled="busy"
              @click="remove(l.id)"
            >
              <Trash2 />
            </button>
          </div>
        </div>
        <p>{{ l.type === "movies" ? "电影" : "剧集" }} · {{ l.rootPath }}</p>
        <details open>
          <summary>最近扫描</summary>
          <p v-if="!history[l.id]?.length">暂无记录</p>
          <p v-for="s in history[l.id]">
            {{ statuses[s.status] }} ·
            {{ new Date(s.finishedAt || s.startedAt).toLocaleString() }} · 文件
            {{ s.filesSeen }} · 新增 {{ s.itemsCreated }} · 更新
            {{ s.itemsUpdated }} · 移除 {{ s.itemsRemoved }}
            {{ s.errorSummary }}
          </p>
        </details>
        <details
          @toggle="($event.target as HTMLDetailsElement).open && entries(l.id)"
        >
          <summary>索引明细</summary>
          <p v-if="!catalog[l.id]?.length">暂无条目</p>
          <p v-for="entry in catalog[l.id]">
            {{ entry.title }} · {{ entry.kind }} ·
            {{ entry.relativePaths?.join("、") }}
          </p>
        </details>
      </section></template
    >
  </div>
</template>
