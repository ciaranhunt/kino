'use strict';

const video = document.getElementById('video');
const message = document.getElementById('message');
const saveStatus = document.getElementById('save-status');
const restart = document.getElementById('restart');
const audioSelect = document.getElementById('audio-track');
const subtitleSelect = document.getElementById('subtitle-track');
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
let progressInfo = {completed: false, positionMs: 0, durationMs: 0};
let resumeOverride = null;
let playAfterLoad = false;
let metadataHandled = false;
let fallbackUsed = false;
let switching = false;
let mode = 'direct';

function destroyHls() {
  if (hls) {
    hls.destroy();
    hls = null;
  }
}

function stopPlaybackSession(target = playback) {
  if (!target?.hls?.url) return;
  const sessionURL = target.hls.url.replace(/\/master\.m3u8$/, '');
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
  if (!ready || !active || !video.videoWidth || video.seeking || video.error ||
      !Number.isFinite(video.duration) || video.duration <= 0) return;
  if (!force && Date.now() - lastQueued < 5000) return;
  const durationMs = Math.round(video.duration * 1000);
  pending = {
    positionMs: Math.min(durationMs, Math.max(0, Math.round(video.currentTime * 1000))),
    durationMs,
    completed: video.ended === true
  };
  lastQueued = Date.now();
  void drainProgress();
}

function trackLabel(track, index, subtitle = false) {
  const parts = [];
  if (track.title) parts.push(track.title);
  if (track.language && String(track.language).toLowerCase() !== String(track.title || '').toLowerCase()) {
    parts.push(track.language);
  }
  if (track.codec) parts.push(String(track.codec).toUpperCase());
  if (track.channels) parts.push(track.channels + ' 声道');
  if (subtitle && track.isExternal) parts.push('外挂');
  if (subtitle && track.isForced) parts.push('强制');
  return parts.join(' · ') || (subtitle ? '字幕 ' : '音轨 ') + (index + 1);
}

function replaceOptions(select, entries) {
  if (!select) return;
  const options = entries.map(entry => {
    const option = document.createElement('option');
    option.value = entry.value;
    option.textContent = entry.label;
    return option;
  });
  if (typeof select.replaceChildren === 'function') {
    select.replaceChildren(...options);
  } else {
    while (select.firstChild) select.removeChild(select.firstChild);
    for (const option of options) select.appendChild(option);
  }
}

function renderTrackControls() {
  const audioTracks = Array.isArray(playback?.audioTracks) ? playback.audioTracks : [];
  const subtitleTracks = Array.isArray(playback?.subtitleTracks) ? playback.subtitleTracks : [];
  const selectedAudio = playback?.selectedAudio || audioTracks[0]?.id || '';
  const selectedSubtitle = playback?.selectedSubtitle || 'none';

  if (audioTracks.length) {
    replaceOptions(audioSelect, audioTracks.map((track, index) => ({
      value: track.id,
      label: trackLabel(track, index)
    })));
    audioSelect.value = selectedAudio;
    audioSelect.disabled = audioTracks.length < 2;
  } else {
    replaceOptions(audioSelect, [{value: '', label: '无可用音轨'}]);
    audioSelect.value = '';
    audioSelect.disabled = true;
  }

  if (subtitleTracks.length) {
    replaceOptions(subtitleSelect, [
      {value: 'none', label: '关闭'},
      ...subtitleTracks.map((track, index) => ({
        value: track.id,
        label: trackLabel(track, index, true)
      }))
    ]);
    subtitleSelect.value = selectedSubtitle;
    subtitleSelect.disabled = false;
  } else {
    replaceOptions(subtitleSelect, [{value: 'none', label: '无可用字幕'}]);
    subtitleSelect.value = 'none';
    subtitleSelect.disabled = true;
  }
}

function removeSubtitleTracks() {
  if (!video.querySelectorAll) return;
  for (const element of video.querySelectorAll('track.kino-subtitle')) element.remove();
}

function revealSelectedSubtitle() {
  if (!playback?.selectedSubtitle || !video.textTracks) return;
  for (let index = 0; index < video.textTracks.length; index += 1) {
    const textTrack = video.textTracks[index];
    if (textTrack.kind === 'subtitles' || textTrack.kind === 'captions') textTrack.mode = 'showing';
  }
}

function attachDirectSubtitle() {
  if (!playback?.selectedSubtitle || !playback.subtitles?.url) return;
  const metadata = (playback.subtitleTracks || []).find(track => track.id === playback.selectedSubtitle) || {};
  const element = document.createElement('track');
  element.className = 'kino-subtitle';
  element.kind = 'subtitles';
  element.label = trackLabel(metadata, 0, true);
  element.srclang = metadata.language || 'und';
  element.src = playback.subtitles.url;
  element.default = true;
  element.addEventListener('error', () => {
    message.textContent = '所选字幕加载失败，视频仍可继续播放。';
  });
  video.appendChild(element);
}

function canFallbackToDirect() {
  if (!playback?.direct?.available) return false;
  if (!playback.selectedAudio) return true;
  const tracks = playback.audioTracks || [];
  const defaultTrack = tracks.find(track => track.isDefault) || tracks[0];
  return !defaultTrack || playback.selectedAudio === defaultTrack.id;
}

async function startDirect() {
  destroyHls();
  removeSubtitleTracks();
  mode = 'direct';
  ready = false;
  active = false;
  metadataHandled = false;
  const directURL = playback?.direct?.url || itemURL + '/stream';
  checkResponse(await fetch(directURL, {method: 'HEAD'}));
  attachDirectSubtitle();
  video.src = directURL;
  if (typeof video.load === 'function') video.load();
}

function startHls(url) {
  destroyHls();
  removeSubtitleTracks();
  mode = 'hls';
  ready = false;
  active = false;
  metadataHandled = false;
  message.textContent = '正在使用自适应串流…';
  const Hls = window.KinoHls;
  if (video.canPlayType && video.canPlayType('application/vnd.apple.mpegurl')) {
    video.src = url;
    return;
  }
  if (!Hls || !Hls.isSupported()) {
    if (canFallbackToDirect()) {
      fallbackUsed = true;
      startDirect().catch(error => { message.textContent = error.message; });
    } else {
      message.textContent = '当前浏览器不支持 HLS 播放，也无法保留所选音轨。';
    }
    return;
  }
  hls = new Hls({
    capLevelToPlayerSize: true,
    startLevel: -1,
    maxBufferLength: 30,
    maxMaxBufferLength: 60,
    subtitleDisplay: Boolean(playback?.selectedSubtitle),
    enableWebVTT: true,
    renderTextTracksNatively: true
  });
  hls.subtitleDisplay = Boolean(playback?.selectedSubtitle);
  hls.on(Hls.Events.MEDIA_ATTACHED, () => hls.loadSource(url));
  if (Hls.Events.SUBTITLE_TRACKS_UPDATED) {
    hls.on(Hls.Events.SUBTITLE_TRACKS_UPDATED, () => {
      if (playback?.selectedSubtitle && Array.isArray(hls.subtitleTracks) && hls.subtitleTracks.length) {
        hls.subtitleTrack = 0;
        revealSelectedSubtitle();
      }
    });
  }
  if (Hls.Events.MANIFEST_PARSED) {
    hls.on(Hls.Events.MANIFEST_PARSED, () => {
      if (playback?.selectedSubtitle && Array.isArray(hls.subtitleTracks) && hls.subtitleTracks.length) {
        hls.subtitleTrack = 0;
      }
      revealSelectedSubtitle();
    });
  }
  hls.on(Hls.Events.ERROR, (_event, data) => {
    const detail = String(data?.details || '').toUpperCase();
    if (detail.includes('SUBTITLE')) {
      message.textContent = '所选字幕加载失败，视频仍可继续播放。';
      if (data?.fatal && !switching && playback?.selectedSubtitle) {
        void switchTracks(playback.selectedAudio || '', 'none');
      }
      return;
    }
    if (!data?.fatal) return;
    destroyHls();
    if (!fallbackUsed && canFallbackToDirect()) {
      fallbackUsed = true;
      message.textContent = '自适应串流中断，正在回退原片播放…';
      startDirect().catch(error => { message.textContent = error.message; });
    } else {
      message.textContent = '自适应串流播放失败。';
    }
  });
  hls.attachMedia(video);
}

async function activatePlayback(url, options = {}) {
  const next = await (await fetch(url).then(checkResponse)).json();
  if (options.replace !== false) {
    stopPlaybackSession();
    destroyHls();
    removeSubtitleTracks();
    video.pause();
    if (typeof video.removeAttribute === 'function') video.removeAttribute('src');
    if (typeof video.load === 'function') video.load();
  }
  playback = next;
  fallbackUsed = false;
  resumeOverride = Number.isFinite(options.resumeAt) ? options.resumeAt : null;
  playAfterLoad = options.autoplay === true;
  renderTrackControls();
  if (playback?.recommended === 'hls' && playback?.hls?.available && playback.hls.url) {
    startHls(playback.hls.url);
  } else {
    await startDirect();
  }
}

async function switchTracks(audioID, subtitleID) {
  if (switching) return;
  switching = true;
  const resumeAt = Number.isFinite(video.currentTime) ? video.currentTime : 0;
  const autoplay = video.paused === false && video.ended !== true;
  saveProgress(true);
  audioSelect.disabled = true;
  subtitleSelect.disabled = true;
  message.textContent = '正在切换播放轨道…';
  const query = new URLSearchParams();
  if (audioID) query.set('audio', audioID);
  query.set('subtitle', subtitleID || 'none');
  try {
    await activatePlayback(itemURL + '/playback?' + query.toString(), {
      resumeAt,
      autoplay,
      replace: true
    });
  } catch (error) {
    message.textContent = '切换轨道失败。' + error.message;
  } finally {
    switching = false;
    renderTrackControls();
  }
}

function metadataLoaded() {
  if (metadataHandled) return;
  metadataHandled = true;
  const durationKnown = Number.isFinite(video.duration) && video.duration > 0;
  let target = resumeOverride;
  if (target === null && durationKnown && !progressInfo.completed &&
      progressInfo.positionMs > 0 && progressInfo.positionMs / 1000 < video.duration) {
    target = progressInfo.positionMs / 1000;
  }
  if (target !== null && target !== undefined && target > 0 && durationKnown && target < video.duration) {
    restoring = true;
    video.currentTime = target;
    if (resumeOverride !== null) {
      message.textContent = '已切换到所选轨道，将从 ' + Math.floor(target) + ' 秒继续';
    } else {
      message.textContent = '已恢复至 ' + Math.floor(target) + ' 秒，点击播放继续观看';
    }
  } else if (!durationKnown) {
    message.textContent = '无法读取视频时长，播放进度暂不可保存';
  } else {
    message.textContent = progressInfo.completed ? '已看完，可重新播放' : '点击播放开始观看';
  }
  ready = true;
  restart.disabled = false;
  revealSelectedSubtitle();
  if (playAfterLoad) {
    playAfterLoad = false;
    video.play().then(() => {
      if (resumeOverride !== null && video.paused !== true) message.textContent = '已切换轨道并继续播放';
    }).catch(error => {
      message.textContent = '无法自动继续播放。' + error.message;
    });
  }
}

async function start() {
  try {
    const item = await (await fetch(itemURL).then(checkResponse)).json();
    if (!['movie', 'episode'].includes(item.kind)) throw new Error('该条目无法播放');
    document.getElementById('title').textContent = item.title;
    document.title = item.title + ' · Kino';
    progressInfo = await (await fetch(itemURL + '/progress').then(checkResponse)).json();
    await activatePlayback(itemURL + '/playback', {replace: false});
  } catch (error) {
    message.textContent = error.message;
  }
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

video.addEventListener('loadedmetadata', metadataLoaded);
video.addEventListener('loadeddata', checkTracks);
video.addEventListener('error', async () => {
  if (switching) return;
  if (fallbackUsed) {
    message.textContent = '当前浏览器无法播放此媒体，请检查编码或稍后重试。';
    return;
  }
  if (mode === 'hls' && canFallbackToDirect()) {
    fallbackUsed = true;
    message.textContent = '自适应串流不可用，正在回退原片播放…';
    try {
      await startDirect();
    } catch (error) {
      message.textContent = error.message;
    }
    return;
  }
  if (mode === 'direct' && playback?.hls?.available && playback.hls.url) {
    fallbackUsed = true;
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
  resumeOverride = null;
  video.currentTime = 0;
  video.play().catch(error => { message.textContent = error.message; });
});
audioSelect?.addEventListener('change', () => {
  void switchTracks(audioSelect.value, subtitleSelect.value || 'none');
});
subtitleSelect?.addEventListener('change', () => {
  void switchTracks(audioSelect.value || '', subtitleSelect.value || 'none');
});
void start();
