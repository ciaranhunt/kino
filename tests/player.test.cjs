// Run with node --test tests/player.test.cjs. Track counters are simulated.
const {test} = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');
const path = require('node:path');
const source = fs.readFileSync(path.join(__dirname, '../internal/web/static/player.js'), 'utf8');

async function player(tracks, options = {}) {
  const windowListeners = {};
  const writes = [];
  const requests = [];
  const listeners = {};
  const makeElement = (tagName = 'div') => {
    const element = {
      tagName,
      children: [],
      className: '',
      textContent: '',
      value: '',
      disabled: false,
      href: '',
      firstChild: null,
      listeners: {},
      addEventListener(event, handler) { this.listeners[event] = handler; },
      replaceChildren(...children) {
        this.children = children;
        this.firstChild = children[0] || null;
        if (!children.some(child => child.value === this.value)) this.value = '';
      },
      appendChild(child) {
        this.children.push(child);
        this.firstChild = this.children[0];
        return child;
      },
      removeChild(child) {
        this.children = this.children.filter(item => item !== child);
        this.firstChild = this.children[0] || null;
      },
      querySelectorAll(selector) {
        if (selector === 'track.kino-subtitle') {
          return this.children.filter(child => child.className === 'kino-subtitle');
        }
        return [];
      },
      remove() {
        if (this.parent) this.parent.removeChild(this);
      }
    };
    return element;
  };
  const video = {
    readyState: 4, duration: 120, currentTime: 2, paused: false, ended: false,
    children: [], textTracks: [],
    ...tracks,
    canPlayType: () => '',
    pause() { this.paused = true; },
    play() { this.paused = false; return Promise.resolve(); },
    load() {},
    removeAttribute(name) { if (name === 'src') this.src = ''; },
    appendChild(child) { child.parent = this; this.children.push(child); return child; },
    removeChild(child) {
      this.children = this.children.filter(item => item !== child);
      child.parent = null;
    },
    querySelectorAll(selector) {
      if (selector === 'track.kino-subtitle') {
        return this.children.filter(child => child.className === 'kino-subtitle');
      }
      return [];
    },
    addEventListener(event, handler) { listeners[event] = handler; }
  };
  const message = makeElement('p');
  const audioSelect = makeElement('select');
  const subtitleSelect = makeElement('select');
  const customFetch = options.fetch;
  const elements = {
    video,
    message,
    'save-status': makeElement('span'),
    restart: makeElement('button'),
    back: makeElement('a'),
    title: makeElement('h1'),
    'audio-track': audioSelect,
    'subtitle-track': subtitleSelect
  };
  elements.restart.disabled = true;
  const context = {
    location: {pathname: '/items/sample/play', href: ''},
    window: {
      addEventListener(event, handler) { windowListeners[event] = handler; },
      ...(options.window || {})
    },
    URLSearchParams,
    document: {
      cookie: '', visibilityState: 'visible', addEventListener() {},
      createElement: makeElement,
      getElementById(id) {
        return elements[id] || makeElement();
      }
    },
    async fetch(url, fetchOptions = {}) {
      requests.push({url, method: fetchOptions.method || 'GET'});
      if (fetchOptions.method === 'PUT') writes.push(JSON.parse(fetchOptions.body));
      if (customFetch) return customFetch(url, fetchOptions);
      if (url.endsWith('/progress')) {
        return {ok: true, status: 200, json: async () => ({completed: false, positionMs: 0, durationMs: 120000})};
      }
      if (url.endsWith('/playback')) {
        return {ok: true, status: 200, json: async () => ({recommended: 'direct', hls: {available: false}})};
      }
      if (fetchOptions.method === 'HEAD') return {ok: true, status: 200};
      return {ok: true, status: 200, json: async () => ({kind: 'movie', title: 'Sample'})};
    }
  };
  vm.runInNewContext(source, context);
  for (let index = 0; index < 5; index += 1) {
    await new Promise(resolve => setImmediate(resolve));
  }
  listeners.loadedmetadata();
  listeners.play();
  listeners.timeupdate();
  listeners.seeked();
  listeners.pause();
  await new Promise(resolve => setImmediate(resolve));
  return {
    message: message.textContent, writes, requests, video, windowListeners, elements, listeners,
    audioSelect, subtitleSelect
  };
}

test('audio-only playback does not overwrite progress', async () => {
  const result = await player({videoWidth: 0, webkitAudioDecodedByteCount: 2000});
  assert.match(result.message, /画面/);
  assert.equal(result.writes.length, 0);
});

test('video without decoded audio warns and saves progress', async () => {
  const result = await player({videoWidth: 640, webkitAudioDecodedByteCount: 0});
  assert.match(result.message, /音频/);
  assert.equal(result.writes.at(-1).positionMs, 2000);
});

test('a missing browser counter does not imply an audio failure', async () => {
  for (const count of [undefined, 3000]) {
    const result = await player({videoWidth: 640, webkitAudioDecodedByteCount: count});
    assert.doesNotMatch(result.message, /未检测/);
    assert.equal(result.writes.at(-1).positionMs, 2000);
  }
});

test('recommended HLS uses the bundled player and falls back to direct on fatal error', async () => {
  const instances = [];
  class FakeHls {
    static isSupported() { return true; }
    static Events = {MEDIA_ATTACHED: 'media_attached', ERROR: 'error'};
    constructor(options) {
      this.options = options;
      this.handlers = {};
      this.destroyed = false;
      instances.push(this);
    }
    on(event, handler) { this.handlers[event] = handler; }
    attachMedia(media) {
      this.media = media;
      if (this.handlers[FakeHls.Events.MEDIA_ATTACHED]) this.handlers[FakeHls.Events.MEDIA_ATTACHED]();
    }
    loadSource(url) { this.source = url; }
    destroy() { this.destroyed = true; }
  }
  const fetch = async (url, options = {}) => {
    if (url.endsWith('/progress')) return {ok: true, status: 200, json: async () => ({completed: false, positionMs: 0, durationMs: 120000})};
    if (url.endsWith('/playback')) {
      return {
        ok: true, status: 200,
        json: async () => ({
          recommended: 'hls',
          direct: {available: true, url: '/api/v1/items/sample/stream'},
          hls: {available: true, url: '/api/v1/playback/session/master.m3u8'}
        })
      };
    }
    if (options.method === 'HEAD') return {ok: true, status: 200};
    if (url.endsWith('/progress')) return {ok: true, status: 200, json: async () => ({})};
    return {ok: true, status: 200, json: async () => ({kind: 'movie', title: 'Sample'})};
  };
  const result = await player({videoWidth: 640, webkitAudioDecodedByteCount: 1000}, {
    window: {KinoHls: FakeHls},
    fetch
  });
  assert.equal(instances.length, 1);
  assert.equal(instances[0].source, '/api/v1/playback/session/master.m3u8');
  assert.equal(instances[0].options.capLevelToPlayerSize, true);
  assert.equal(instances[0].options.startLevel, -1);
  instances[0].handlers.error(null, {fatal: true});
  await new Promise(resolve => setImmediate(resolve));
  assert.equal(instances[0].destroyed, true);
  assert.equal(result.video.src, '/api/v1/items/sample/stream');
  assert.match(result.message, /回退|观看|播放/);
});

test('direct playback renders audio choices and attaches the selected WebVTT subtitle', async () => {
  const decision = {
    recommended: 'direct',
    reason: 'client_compatible',
    direct: {available: true, url: '/api/v1/items/sample/stream'},
    hls: {available: true, url: '/api/v1/playback/session-direct/master.m3u8'},
    selectedAudio: 'audio-0',
    selectedSubtitle: 'subtitle-1',
    audioTracks: [
      {id: 'audio-0', codec: 'aac', language: 'zho', channels: 2, isDefault: true},
      {id: 'audio-1', codec: 'ac3', language: 'eng', channels: 6, isDefault: false}
    ],
    subtitleTracks: [
      {id: 'subtitle-0', codec: 'subrip', language: 'eng', isExternal: false},
      {id: 'subtitle-1', codec: 'subrip', language: 'zho', isExternal: true}
    ],
    subtitles: {
      available: true,
      url: '/api/v1/playback/session-direct/subtitles/subtitle-1.vtt',
      hlsUrl: '/api/v1/playback/session-direct/subtitles/subtitle-1/index.m3u8'
    }
  };
  const fetch = async (url, options = {}) => {
    if (url.endsWith('/progress')) {
      return {ok: true, status: 200, json: async () => ({completed: false, positionMs: 0, durationMs: 120000})};
    }
    if (url.endsWith('/playback')) return {ok: true, status: 200, json: async () => decision};
    if (options.method === 'HEAD') return {ok: true, status: 200};
    return {ok: true, status: 200, json: async () => ({kind: 'movie', title: 'Sample'})};
  };
  const result = await player({videoWidth: 640, webkitAudioDecodedByteCount: 1000}, {fetch});
  assert.equal(result.audioSelect.disabled, false);
  assert.deepEqual(result.audioSelect.children.map(option => option.value), ['audio-0', 'audio-1']);
  assert.match(result.audioSelect.children[1].textContent, /AC3/);
  assert.equal(result.subtitleSelect.children.length, 3);
  assert.equal(result.subtitleSelect.value, 'subtitle-1');
  assert.equal(result.video.children.length, 1);
  assert.equal(result.video.children[0].kind, 'subtitles');
  assert.equal(result.video.children[0].src, decision.subtitles.url);
  assert.equal(result.video.children[0].default, true);
  result.video.children[0].listeners.error();
  assert.match(result.elements.message.textContent, /字幕加载失败/);
});

test('changing audio recreates the playback session and resumes at the previous position', async () => {
  const instances = [];
  class FakeHls {
    static isSupported() { return true; }
    static Events = {MEDIA_ATTACHED: 'media_attached', ERROR: 'error'};
    constructor(options) {
      this.options = options;
      this.handlers = {};
      this.destroyed = false;
      instances.push(this);
    }
    on(event, handler) { this.handlers[event] = handler; }
    attachMedia(media) {
      this.media = media;
      if (this.handlers[FakeHls.Events.MEDIA_ATTACHED]) this.handlers[FakeHls.Events.MEDIA_ATTACHED]();
    }
    loadSource(url) { this.source = url; }
    destroy() { this.destroyed = true; }
  }
  const tracks = {
    audioTracks: [
      {id: 'audio-0', codec: 'aac', language: 'zho', channels: 2, isDefault: true},
      {id: 'audio-1', codec: 'aac', language: 'eng', channels: 2, isDefault: false}
    ],
    subtitleTracks: [
      {id: 'subtitle-0', codec: 'subrip', language: 'zho', isExternal: false}
    ]
  };
  const initial = {
    recommended: 'direct', reason: 'client_compatible',
    direct: {available: true, url: '/api/v1/items/sample/stream'},
    hls: {available: true, url: '/api/v1/playback/session-old/master.m3u8'},
    selectedAudio: 'audio-0', selectedSubtitle: 'subtitle-0', ...tracks,
    subtitles: {available: true, url: '/api/v1/playback/session-old/subtitles/subtitle-0.vtt'}
  };
  const switched = {
    recommended: 'hls', reason: 'audio_track',
    direct: {available: true, url: '/api/v1/items/sample/stream'},
    hls: {available: true, url: '/api/v1/playback/session-new/master.m3u8'},
    selectedAudio: 'audio-1', selectedSubtitle: 'subtitle-0', ...tracks,
    subtitles: {available: true, url: '/api/v1/playback/session-new/subtitles/subtitle-0.vtt'}
  };
  const fetch = async (url, options = {}) => {
    if (url === '/api/v1/playback/session-old' && options.method === 'DELETE') {
      return {ok: true, status: 204, json: async () => ({})};
    }
    if (url.endsWith('/progress')) {
      return {ok: true, status: 200, json: async () => ({completed: false, positionMs: 0, durationMs: 120000})};
    }
    if (url.includes('/playback?')) {
      return {ok: true, status: 200, json: async () => switched};
    }
    if (url.endsWith('/playback')) return {ok: true, status: 200, json: async () => initial};
    if (options.method === 'HEAD') return {ok: true, status: 200};
    return {ok: true, status: 200, json: async () => ({kind: 'movie', title: 'Sample'})};
  };
  const result = await player({videoWidth: 640, webkitAudioDecodedByteCount: 1000}, {
    window: {KinoHls: FakeHls},
    fetch
  });
  result.video.currentTime = 42;
  result.audioSelect.value = 'audio-1';
  result.audioSelect.listeners.change();
  for (let index = 0; index < 3; index += 1) {
    await new Promise(resolve => setImmediate(resolve));
  }
  assert.ok(result.requests.some(request =>
    request.url === '/api/v1/items/sample/playback?audio=audio-1&subtitle=subtitle-0'));
  assert.ok(result.requests.some(request =>
    request.url === '/api/v1/playback/session-old' && request.method === 'DELETE'));
  assert.equal(instances.length, 1);
  assert.equal(instances[0].source, '/api/v1/playback/session-new/master.m3u8');
  assert.equal(instances[0].options.subtitleDisplay, true);
  result.listeners.loadedmetadata();
  assert.equal(result.video.currentTime, 42);
  assert.equal(result.video.paused, false);
});

test('a subtitle HLS error reports a message without stopping video playback', async () => {
  const instances = [];
  class FakeHls {
    static isSupported() { return true; }
    static Events = {MEDIA_ATTACHED: 'media_attached', ERROR: 'error'};
    constructor(options) {
      this.options = options;
      this.handlers = {};
      this.destroyed = false;
      instances.push(this);
    }
    on(event, handler) { this.handlers[event] = handler; }
    attachMedia(media) {
      this.media = media;
      this.handlers.media_attached();
    }
    loadSource(url) { this.source = url; }
    destroy() { this.destroyed = true; }
  }
  const fetch = async (url, options = {}) => {
    if (url.endsWith('/progress')) {
      return {ok: true, status: 200, json: async () => ({completed: false, positionMs: 0, durationMs: 120000})};
    }
    if (url.endsWith('/playback')) {
      return {
        ok: true, status: 200,
        json: async () => ({
          recommended: 'hls',
          direct: {available: true, url: '/api/v1/items/sample/stream'},
          hls: {available: true, url: '/api/v1/playback/session/master.m3u8'},
          selectedAudio: 'audio-0', selectedSubtitle: 'subtitle-0',
          audioTracks: [{id: 'audio-0', codec: 'aac', isDefault: true}],
          subtitleTracks: [{id: 'subtitle-0', codec: 'subrip', language: 'zho'}],
          subtitles: {available: true, url: '/api/v1/playback/session/subtitles/subtitle-0.vtt'}
        })
      };
    }
    if (options.method === 'HEAD') return {ok: true, status: 200};
    return {ok: true, status: 200, json: async () => ({kind: 'movie', title: 'Sample'})};
  };
  const result = await player({videoWidth: 640, webkitAudioDecodedByteCount: 1000}, {
    window: {KinoHls: FakeHls},
    fetch
  });
  instances[0].handlers.error(null, {
    fatal: false,
    details: 'SUBTITLE_TRACK_LOAD_ERROR'
  });
  assert.equal(instances[0].destroyed, false);
  assert.match(result.elements.message.textContent, /字幕加载失败/);
});
