// SPDX-License-Identifier: AGPL-3.0-only
// index.js of an empty React Native app that runs the scenarios (see README.md).
import { AppRegistry, Text } from 'react-native';
import React from 'react';
import { name as appName } from './app.json';
const H = 'http://127.0.0.1:8091';
globalThis.__RUNTIME_ENV = { origin: 'http://127.0.0.1:8080', clientId: 'https://apps.example.test/client.json', redirectUri: 'https://apps.example.test/cb', sinkUrl: H, codeUrl: H };
AppRegistry.registerComponent(appName, () => () => React.createElement(Text, null, 'scenarios'));
// Stands in for react-native-get-random-values. Not random enough for an app.
globalThis.crypto = { getRandomValues: (a) => { for (let i = 0; i < a.length; i++) a[i] = Math.floor(Math.random() * 256); return a; }, randomUUID: () => "xxxxxxxx-xxxx-4xxx-8xxx-xxxxxxxxxxxx".replace(/x/g, () => Math.floor(Math.random() * 16).toString(16)) };
// An event stream over XMLHttpRequest, which hands out text as it arrives.
const plain = globalThis.fetch;
globalThis.fetch = (url, init = {}) => {
  const h = new Headers(init.headers);
  if (!(h.get('accept') || '').includes('text/event-stream')) return plain(url, init);
  return new Promise((res, rej) => {
    const x = new XMLHttpRequest(); let at = 0, wake = null, ended = false; const q = [];
    const enc = new TextEncoder(); const kick = () => { wake && wake(); wake = null; };
    const take = () => { const t = x.responseText.slice(at); at = x.responseText.length; if (t) q.push(enc.encode(t)); kick(); };
    const reader = { read: async () => { while (!q.length && !ended) await new Promise((r) => (wake = r)); return q.length ? { value: q.shift(), done: false } : { value: undefined, done: true }; }, cancel: async () => { ended = true; x.abort(); kick(); }, releaseLock() {} };
    x.onreadystatechange = () => { if (x.readyState === 2) res({ ok: x.status >= 200 && x.status < 300, status: x.status, headers: new Headers({ 'content-type': x.getResponseHeader('content-type') || '' }), body: { getReader: () => reader, cancel: reader.cancel }, text: async () => '' }); };
    x.onprogress = take; x.onload = () => { take(); ended = true; kick(); }; x.onerror = () => { ended = true; kick(); rej(new TypeError('failed')); };
    init.signal && init.signal.addEventListener('abort', () => { ended = true; x.abort(); kick(); rej(new Error('aborted')); });
    x.open('GET', url); h.forEach((v, k) => x.setRequestHeader(k, v)); x.send();
  });
};
setTimeout(() => {
  try { require('./scenarios.js'); globalThis.__runScenarios((l) => console.log(l)).catch((e) => console.log('RUNTIME CRASH ' + e)); }
  catch (e) { console.log('RUNTIME LOAD FAIL ' + (e && e.stack || e)); }
}, 1500);
