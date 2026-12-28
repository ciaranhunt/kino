'use strict';

const video = document.getElementById('video');
const message = document.getElementById('message');
const saveStatus = document.getElementById('save-status');
const restart = document.getElementById('restart');
const itemID = location.pathname.split('/')[2];
const itemURL = '/api/v1/items/' + encodeURIComponent(itemID);
document.getElementById('back').href = '/items/' + encodeURIComponent(itemID);

let ready = false;
let active = false;
let restoring = false;
let pending = null;
let saving = false;
let lastQueued = 0;
let hls = null;
let playback = null;
let mode = 'direct';
let metadataHandled = false;
let fallbackUsed = false;

function destroyHls() {
  if (hls) {
    hls.destroy();
    hls = null;
  }
}

function stopPlaybackSession() {
  if (!playback?.hls?.url) return;
  const sessionURL = playback.hls.url.replace(/\/master\.m3u8$/, '');
  fetch(sessionURL, {
    method: 'DELETE',
    headers: {'X-CSRF-Token': csrfToken()},
    keepalive: true
  }).catch(() => {});
}

function checkResponse(response) {
  if (response.status === 401) {
    video.pause();
    location.href = '/login';
    throw new Error('请重新登录');
  }
  if (response.status === 404) {
    video.pause();
    throw new Error('媒体不存在或无访问权限');
  }
  if (!response.ok) throw new Error('请求失败，请稍后重试');
  return response;
}

function csrfToken() {
  const cookie = document.cookie.split('; ').find(value => value.startsWith('kino_csrf='));
  return cookie ? decodeURIComponent(cookie.slice('kino_csrf='.length)) : '';
}

async function drainProgress() {
  if (saving) return;
  saving = true;
  try {
    while (pending) {
      const progress = pending;
      pending = null;
      const response = await fetch(itemURL + '/progress', {
        method: 'PUT',
        headers: {'Content-Type': 'application/json', 'X-CSRF-Token': csrfToken()},
        body: JSON.stringify(progress),
        keepalive: true
      });
      checkResponse(response);
      saveStatus.textContent = progress.completed ? '已看完' : '播放进度已保存';
    }
  } catch (error) {
    saveStatus.textContent = '进度保存失败。' + error.message;
  } finally {
    saving = false;
    if (pending) void drainProgress();
  }
}

function saveProgress(force = false) {
  if (!ready || !active || !video.videoWidth || video.seeking || video.error || !Number.isFinite(video.duration) || video.duration <= 0) return;
  if (!force && Date.now() - lastQueued < 5000) return;
  const durationMs = Math.round(video.duration * 1000);
  pending = {
    positionMs: Math.min(durationMs, Math.max(0, Math.round(video.currentTime * 1000))),
    durationMs,
    completed: video.ended
  };
  lastQueued = Date.now();
  void drainProgress();
}

async function start() {
  try {
    const item = await (await fetch(itemURL).then(checkResponse)).json();
    if (!['movie', 'episode'].includes(item.kind)) throw new Error('该条目无法播放');
    document.getElementById('title').textContent = item.title;
    document.title = item.title + ' · Kino';
    const progress = await (await fetch(itemURL + '/progress').then(checkResponse)).json();
    try {
      playback = await (await fetch(itemURL + '/playback').then(checkResponse)).json();
    } catch (error) {
      if (error.message === '请重新登录') throw error;
      playback = null;
    }
    const metadata = () => {
      if (metadataHandled) return;
      metadataHandled = true;
      if (!Number.isFinite(video.duration) || video.duration <= 0) {
        message.textContent = '无法读取视频时长，播放进度暂不可保存';
        return;
      }
      if (!progress.completed && progress.positionMs > 0 && progress.positionMs / 1000 < video.duration) {
        restoring = true;
        video.currentTime = progress.positionMs / 1000;
        message.textContent = '已恢复至 ' + Math.floor(progress.positionMs / 1000) + ' 秒，点击播放继续观看';
      } else {
        message.textContent = progress.completed ? '已看完，可重新播放' : '点击播放开始观看';
      }
      ready = true;
      restart.disabled = false;
    };
    video.addEventListener('loadedmetadata', metadata);
    video.addEventListener('error', async () => {
      if (fallbackUsed) {
        message.textContent = '当前浏览器无法播放此媒体，请检查编码或稍后重试。';
        return;
      }
      fallbackUsed = true;
      if (mode === 'hls' && playback?.direct?.available) {
        message.textContent = '自适应串流不可用，正在回退原片播放…';
        try {
          await startDirect();
        } catch (error) {
          message.textContent = error.message;
        }
        return;
      }
      if (mode === 'direct' && playback?.hls?.available && playback.hls.url) {
        message.textContent = '原片播放不兼容，正在切换自适应串流…';
        startHls(playback.hls.url);
        return;
      }
      try {
        checkResponse(await fetch(itemURL + '/stream', {method: 'HEAD'}));
        message.textContent = video.error?.code === 2
          ? '媒体读取失败，请检查网络后重试'
          : '当前浏览器无法直接播放此容器或编码，且没有可用的自适应串流。';
      } catch (error) {
        message.textContent = error.message;
      }
    });
    if (playback?.recommended === 'hls' && playback?.hls?.available && playback.hls.url) {
      startHls(playback.hls.url);
    } else {
      await startDirect();
    }
  } catch (error) {
    message.textContent = error.message;
  }
}

async function startDirect() {
  destroyHls();
  mode = 'direct';
  checkResponse(await fetch(itemURL + '/stream', {method: 'HEAD'}));
  video.src = itemURL + '/stream';
}

function startHls(url) {
  destroyHls();
  mode = 'hls';
  message.textContent = '正在使用自适应串流…';
  const Hls = window.KinoHls;
  if (video.canPlayType && video.canPlayType('application/vnd.apple.mpegurl')) {
    video.src = url;
    return;
  }
  if (!Hls || !Hls.isSupported()) {
    if (playback?.direct?.available) {
      fallbackUsed = true;
      startDirect().catch(error => { message.textContent = error.message; });
    } else {
      message.textContent = '当前浏览器不支持 HLS 播放。';
    }
    return;
  }
  hls = new Hls({
    capLevelToPlayerSize: true,
    startLevel: -1,
    maxBufferLength: 30,
    maxMaxBufferLength: 60
  });
  hls.on(Hls.Events.MEDIA_ATTACHED, () => hls.loadSource(url));
  hls.on(Hls.Events.ERROR, (_event, data) => {
    if (!data.fatal) return;
    destroyHls();
    if (!fallbackUsed && playback?.direct?.available) {
      fallbackUsed = true;
      message.textContent = '自适应串流中断，正在回退原片播放…';
      startDirect().catch(error => { message.textContent = error.message; });
    } else {
      message.textContent = '自适应串流播放失败。';
    }
  });
  hls.attachMedia(video);
}

// Some browsers play only the supported track without firing an error.
function checkTracks() {
  if (!ready || video.error || video.seeking || video.readyState < 2) return;
  if (!video.videoWidth) {
    message.textContent = '未检测到可播放的画面，可能仅支持音轨。不会保存本次播放进度。';
  } else if (video.currentTime >= 1 && video.webkitAudioDecodedByteCount === 0) {
    message.textContent = '未检测到音频解码。视频可能没有音轨，或浏览器不支持当前音频编码。';
  }
}
video.addEventListener('loadeddata', checkTracks);
video.addEventListener('timeupdate', () => {
  checkTracks();
  saveProgress();
});
video.addEventListener('play', () => { active = true; });
video.addEventListener('pause', () => saveProgress(true));
video.addEventListener('seeked', () => {
  if (restoring) {
    restoring = false;
    return;
  }
  active = true;
  saveProgress(true);
});
video.addEventListener('ended', () => saveProgress(true));
document.addEventListener('visibilitychange', () => {
  if (document.visibilityState === 'hidden') saveProgress(true);
});
window.addEventListener('pagehide', () => {
  saveProgress(true);
  destroyHls();
  stopPlaybackSession();
});
restart.addEventListener('click', () => {
  active = true;
  video.currentTime = 0;
  video.play().catch(error => { message.textContent = error.message; });
});
void start();
