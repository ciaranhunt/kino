// Run with node --test tests/player.test.cjs. Track counters are simulated.
const {test} = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');
const path = require('node:path');
const source = fs.readFileSync(path.join(__dirname, '../internal/web/static/player.js'), 'utf8');

async function player(tracks, options = {}) {
  const listeners = {};
  const windowListeners = {};
  const writes = [];
  const requests = [];
  const video = {
    readyState: 4, duration: 120, currentTime: 2, ...tracks,
    canPlayType: () => '',
    pause() {},
    addEventListener(event, handler) { listeners[event] = handler; }
  };
  const message = {};
  const elements = {
    video,
    message,
    'save-status': {},
    restart: {disabled: true, addEventListener() {}}
  };
  const context = {
    location: {pathname: '/items/sample/play', href: ''},
    window: {
      addEventListener(event, handler) { windowListeners[event] = handler; },
      ...(options.window || {})
    },
    document: {
      cookie: '', visibilityState: 'visible', addEventListener() {},
      getElementById(id) {
        return elements[id] || {addEventListener() {}};
      }
    },
    async fetch(url, options = {}) {
      requests.push({url, method: options.method || 'GET'});
      if (options.method === 'PUT') writes.push(JSON.parse(options.body));
      if (options.fetch) return options.fetch(url, options);
      if (url.endsWith('/progress')) {
        return {ok: true, status: 200, json: async () => ({completed: false, positionMs: 0, durationMs: 120000})};
      }
      if (url.endsWith('/playback')) {
        return {ok: true, status: 200, json: async () => ({recommended: 'direct', hls: {available: false}})};
      }
      if (options.method === 'HEAD') return {ok: true, status: 200};
      return {ok: true, status: 200, json: async () => ({kind: 'movie', title: 'Sample'})};
    }
  };
  if (options.fetch) {
    context.fetch = options.fetch;
  }
  vm.runInNewContext(source, context);
  await new Promise(resolve => setImmediate(resolve));
  listeners.loadedmetadata();
  listeners.play();
  listeners.timeupdate();
  listeners.seeked();
  listeners.pause();
  await new Promise(resolve => setImmediate(resolve));
  return {message: message.textContent, writes, requests, video, windowListeners, elements};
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
