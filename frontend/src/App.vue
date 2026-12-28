<script setup lang="ts">
import { ref, onMounted } from "vue";
import {
  House,
  LibraryBig,
  Search,
  Settings2,
  LogOut,
  ArrowRight,
  RotateCcw,
  ChevronLeft,
  Eye,
  EyeOff,
} from "lucide-vue-next";
import {
  api,
  me,
  refresh,
  route,
  id,
  action,
  error,
  report,
  libraries,
  type User,
} from "./store";
import Browse from "./Browse.vue";
import Settings from "./Settings.vue";
const setup = route === "setup",
  auth = setup || route === "login",
  play = action === "play";
const name = ref(""),
  password = ref(""),
  busy = ref(false),
  visible = ref(false);
const params = new URLSearchParams(location.search),
  query = ref(params.get("query") || "");
const tab = ref(route === "admin" ? 2 : id || params.has("all") ? 1 : 0);
async function login() {
  busy.value = true;
  error.value = "";
  try {
    await api(setup ? "setup" : "session", "POST", {
      username: name.value.trim(),
      password: password.value,
    });
    location.replace("/libraries");
  } catch (e) {
    report(e);
    busy.value = false;
  }
}
async function logout() {
  try {
    await api("session", "DELETE");
    location.replace("/login");
  } catch (e) {
    report(e);
  }
}
onMounted(async () => {
  if (auth) return;
  if (play) {
    const { default: Hls } = await import("hls.js");
    (window as Window & { KinoHls?: typeof Hls }).KinoHls = Hls;
    const script = document.createElement("script");
    script.src = "/static/player.js";
    document.body.append(script);
    return;
  }
  try {
    await refresh();
    me.value = await api<User>("me");
  } catch (e) {
    report(e);
  }
});
</script>
<template>
  <div v-if="auth" class="auth">
    <div class="orbit" aria-hidden="true"><i /><i /><i /><i /><b /></div>
    <form class="glass signin" @submit.prevent="login">
      <div class="brand"><span class="mark" />Kino</div>
      <h1>{{ setup ? "设置你的影院" : "欢迎回来" }}</h1>
      <p>
        {{
          setup
            ? "创建首个管理员账号，管理媒体库和家庭成员。"
            : "登录后，继续上次的观看。"
        }}
      </p>
      <label
        >用户名<input
          name="username"
          autocomplete="username"
          required
          v-model="name"
          placeholder="输入用户名"
      /></label>
      <label
        >密码
        <div class="secret">
          <input
            name="password"
            :type="visible ? 'text' : 'password'"
            :autocomplete="setup ? 'new-password' : 'current-password'"
            :minlength="setup ? 12 : 1"
            required
            v-model="password"
            :placeholder="setup ? '至少 12 个字符' : '输入密码'"
          /><button
            type="button"
            :aria-label="visible ? '隐藏密码' : '显示密码'"
            @click="visible = !visible"
          >
            <EyeOff v-if="visible" /><Eye v-else />
          </button></div
      ></label>
      <div role="alert" v-if="error">{{ error }}</div>
      <button class="primary" :disabled="busy">
        {{ setup ? "创建管理员" : "登录" }}<ArrowRight />
      </button>
    </form>
  </div>
  <main v-else-if="play" class="cinema">
    <a id="back"><ChevronLeft />返回详情</a>
    <h1 id="title">正在加载</h1>
    <video
      id="video"
      controls
      playsinline
      preload="metadata"
      aria-label="媒体播放器"
    ></video>
    <div class="track-controls" role="group" aria-label="播放轨道">
      <label class="glass">
        <span>音轨</span>
        <select id="audio-track" aria-label="选择音轨" disabled></select>
      </label>
      <label class="glass">
        <span>字幕</span>
        <select id="subtitle-track" aria-label="选择字幕" disabled></select>
      </label>
    </div>
    <p id="message" role="status">正在读取播放信息…</p>
    <button id="restart" disabled><RotateCcw />从头播放</button>
    <span id="save-status" role="status" />
  </main>
  <template v-else>
    <header class="glass">
      <a class="brand" href="/libraries"><span class="mark" />Kino</a>
      <nav
        :style="{ '--tab': tab }"
        @mouseleave="
          tab = route === 'admin' ? 2 : id || params.has('all') ? 1 : 0
        "
      >
        <i />
        <a href="/libraries" @mouseenter="tab = 0"><House />首页</a>
        <a href="/libraries?all" @mouseenter="tab = 1"><LibraryBig />媒体库</a>
        <a
          v-if="me?.role === 'administrator'"
          href="/admin/libraries"
          @mouseenter="tab = 2"
          ><Settings2 />设置</a
        >
      </nav>
      <form
        class="search"
        :action="
          route === 'libraries' && id ? '/libraries/' + id : '/libraries'
        "
      >
        <Search /><input
          aria-label="搜索"
          type="search"
          name="query"
          maxlength="65"
          v-model="query"
          :placeholder="
            route === 'libraries' && id ? '搜索当前库' : '搜索电影、剧集'
          "
        />
      </form>
      <button @click="logout" title="退出登录" aria-label="退出登录">
        <LogOut />
      </button>
    </header>
    <main>
      <div role="alert" v-if="error">{{ error }}</div>
      <template v-if="me"
        ><Settings v-if="route === 'admin'" /><Browse
          v-else
          :libraries="libraries"
      /></template>
      <p v-else-if="!error">正在加载…</p>
    </main>
  </template>
</template>
