<script setup lang="ts">
import { ref, onMounted, onUnmounted, computed } from "vue";
import {
  Play,
  ChevronRight,
  ChevronLeft,
  Film,
  Tv,
  ArrowUpRight,
} from "lucide-vue-next";
import {
  api,
  artworkVersion,
  refresh,
  id,
  route,
  art,
  label,
  clock,
  report,
  type Item,
  type Library,
  type Page,
} from "./store";
import Poster from "./Poster.vue";
const { libraries } = defineProps<{ libraries: Library[] }>();
const params = new URLSearchParams(location.search),
  query = params.get("query")?.trim() || "",
  all = params.has("all"),
  detail = route === "items",
  home = !id && !all && !query;
const sections = ref<{ lib: Library; page: Page }[]>([]),
  resume = ref<Item[]>([]),
  current = ref<Item>(),
  progress = ref<{ positionMs: number; completed: boolean }>(),
  loading = ref(true),
  busy = ref(false),
  slide = ref(0);
const featured = computed(() =>
  sections.value
    .flatMap((s) => s.page.items)
    .filter((i) => i.hasArtwork)
    .slice(0, 6),
);
const hero = computed(() => featured.value[slide.value]);
function page(lib: Library, cursor = "") {
  return api<Page>(
    "libraries/" +
      lib.id +
      "/items?" +
      new URLSearchParams({
        query,
        cursor,
        limit: home ? "18" : "48",
        ...(home ? { sort: "recent" } : {}),
        parentId: detail ? id : "",
      }),
  );
}
async function more(section: (typeof sections.value)[number]) {
  busy.value = true;
  try {
    const p = await page(section.lib, section.page.nextCursor);
    section.page.items.push(...p.items);
    section.page.nextCursor = p.nextCursor;
  } catch (e) {
    report(e);
  } finally {
    busy.value = false;
  }
}
let loadedVersion = "";
async function load() {
  const version = artworkVersion.value;
  try {
    if (detail) {
      const item = (current.value = await api<Item>("items/" + id));
      document.title = item.title + " · Kino";
      if (["episode", "movie"].includes(item.kind))
        progress.value = await api("items/" + id + "/progress");
      else
        sections.value = [
          {
            lib: libraries.find((l) => l.id === item.libraryId)!,
            page: {
              items: item.children || [],
              nextCursor: item.childrenNextCursor,
            },
          },
        ];
    } else {
      sections.value = await Promise.all(
        libraries
          .filter((l) => !id || id === l.id)
          .map(async (lib) => ({ lib, page: await page(lib) })),
      );
      if (home) resume.value = (await api<Page>("continue-watching")).items;
    }
    loadedVersion = version;
  } catch (e) {
    report(e);
  } finally {
    loading.value = false;
  }
}

let timer: number | undefined;
let checking = false;
async function checkArtwork() {
  if (document.hidden || checking || busy.value || loading.value) return;
  checking = true;
  try {
    await refresh();
    if (loadedVersion !== artworkVersion.value) await load();
  } catch (e) {
    report(e);
  } finally {
    checking = false;
  }
}
onMounted(() => {
  void load();
  if (artworkVersion.value) {
    timer = window.setInterval(checkArtwork, 15000);
    document.addEventListener("visibilitychange", checkArtwork);
  }
});
onUnmounted(() => {
  window.clearInterval(timer);
  document.removeEventListener("visibilitychange", checkArtwork);
});
</script>
<template>
  <p v-if="loading">正在加载媒体…</p>
  <template v-else>
    <template v-if="current">
      <a
        class="back"
        :href="
          current.parentId
            ? '/items/' + current.parentId
            : '/libraries/' + current.libraryId
        "
        ><ChevronLeft />返回上一级</a
      >
      <section class="detail">
        <Poster :item="current" />
        <div>
          <small>{{ label(current) }}　{{ current.year }}</small>
          <h1>{{ current.title }}</h1>
          <p>{{ current.overview || "暂无简介" }}</p>
          <a v-if="progress" class="primary" :href="'/items/' + id + '/play'"
            ><Play fill="currentColor" />{{
              progress.completed
                ? "重新播放"
                : progress.positionMs
                  ? "继续观看 · " + clock(progress.positionMs)
                  : "播放"
            }}</a
          >
        </div>
      </section></template
    >
    <template v-else>
      <section v-if="home && hero" class="hero">
        <img :src="art(hero)" alt="" class="haze" />
        <div class="copy">
          <small
            ><span class="spark" /> 私人放映　 /　{{ label(hero) }}　{{
              hero.year
            }}</small
          >
          <h1>{{ hero.title }}</h1>
          <p>{{ hero.overview }}</p>
          <a :href="'/items/' + hero.id" class="primary"
            >查看详情<ArrowUpRight
          /></a>
        </div>
        <div class="stack">
          <img
            v-for="n in Math.min(3, featured.length)"
            :key="featured[(slide + n - 1) % featured.length].id"
            :src="art(featured[(slide + n - 1) % featured.length])"
            alt=""
            @error="
              ($event.target as HTMLImageElement).style.visibility = 'hidden'
            "
          />
        </div>
        <div class="dots">
          <button
            v-for="(_, n) in featured"
            :aria-label="'展示第 ' + (n + 1) + ' 项'"
            :aria-pressed="slide === n"
            @click="slide = n"
          />
        </div>
      </section>
      <h1 v-if="query">搜索「{{ query }}」</h1>
      <h1 v-else-if="!home">{{ id ? sections[0]?.lib.name : "媒体库" }}</h1>
      <section v-if="resume.length">
        <h2>继续观看</h2>
        <div class="rail">
          <Poster v-for="i in resume" :key="i.id" :item="i" />
        </div>
      </section>
      <div class="filters" v-if="!query">
        <a
          v-for="lib in libraries"
          :href="'/libraries/' + lib.id"
          :class="{ active: id === lib.id }"
          ><Film v-if="lib.type === 'movies'" /><Tv v-else />{{ lib.name }}</a
        >
      </div>
      <p v-if="!libraries.length">暂无可访问的媒体库。</p>
    </template>
    <section v-for="section in sections" :key="section.lib.id">
      <div class="row" v-if="!id || detail || query">
        <h2>
          {{
            detail
              ? current?.kind === "series"
                ? "选择季"
                : "剧集列表"
              : section.lib.name
          }}
        </h2>
        <a v-if="home" :href="'/libraries/' + section.lib.id"
          >查看全部<ChevronRight
        /></a>
      </div>
      <p v-if="!section.page.items.length">
        {{ query ? "没有匹配的条目" : "暂无条目" }}
      </p>
      <div :class="home ? 'rail' : 'grid'">
        <Poster v-for="i in section.page.items" :key="i.id" :item="i" />
      </div>
      <button
        class="more"
        v-if="!home && section.page.nextCursor"
        :disabled="busy"
        @click="more(section)"
      >
        加载更多
      </button>
    </section>
  </template>
</template>
