import { ref } from "vue";
export interface Library {
  id: string;
  name: string;
  type: "movies" | "series";
  rootPath?: string;
}
export interface User {
  id: string;
  username: string;
  role: string;
  enabled: boolean;
  libraryIds: string[];
}
export interface Item {
  id: string;
  title: string;
  kind: string;
  libraryId: string;
  parentId?: string;
  year?: number;
  overview?: string;
  hasArtwork: boolean;
  seasonNumber?: number;
  episodeNumber?: number;
  children?: Item[];
  childrenNextCursor?: string;
  positionMs?: number;
  durationMs?: number;
}
export interface Page {
  items: Item[];
  nextCursor?: string;
}
export const [route, id, action] = location.pathname.split("/").slice(1);
export const me = ref<User>(),
  libraries = ref<Library[]>([]),
  artworkVersion = ref(""),
  error = ref("");
export function report(e: unknown) {
  error.value = e instanceof Error ? e.message : "操作失败";
}
export async function api<T = void>(
  path: string,
  method = "GET",
  data?: unknown,
): Promise<T> {
  const token =
    document.cookie
      .split("; ")
      .find((c) => c.startsWith("kino_csrf="))
      ?.split("=")[1] || "";
  const r = await fetch("/api/v1/" + path, {
    method,
    headers: {
      "Content-Type": "application/json",
      "X-CSRF-Token": decodeURIComponent(token),
    },
    body: JSON.stringify(data),
  });
  if (!r.ok) {
    if (r.status === 401 && route !== "login") location.assign("/login");
    throw Error(
      r.status === 401
        ? "用户名或密码错误"
        : r.status === 409 && path !== "sync"
          ? "操作冲突，请刷新后重试"
          : (await r.json().catch(() => null))?.message ||
            "请求失败，请稍后重试",
    );
  }
  return r.status === 204 ? (undefined as T) : r.json();
}
export async function refresh() {
  const result = await api<{ items: Library[]; artworkVersion?: string }>(
    "libraries",
  );
  libraries.value = result.items;
  artworkVersion.value = result.artworkVersion || "";
}
export const art = (i: Item) =>
  "/api/v1/items/" +
  i.id +
  "/artwork" +
  (artworkVersion.value ? "?v=" + artworkVersion.value : "");
export const label = (i: Item) =>
  ({
    movie: "电影",
    series: "剧集",
    season: "季",
    episode: "第 " + (i.episodeNumber ?? "—") + " 集",
  })[i.kind];
export function clock(n: number) {
  return (
    Math.floor(n / 60000) +
    ":" +
    String(Math.floor(n / 1000) % 60).padStart(2, "0")
  );
}
