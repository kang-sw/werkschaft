// Shared test helper for the generated classic model picker runtime.
// Loads the same generated classic script the browser bundles carry, plus the
// whiteboard layout-phase scheduler it depends on, into an existing vm context.
"use strict";

const fs = require("node:fs");
const path = require("node:path");
const vm = require("node:vm");

const dashboardAssets = path.join(__dirname, "..", "assets");
const whiteboardAssets = path.join(__dirname, "..", "..", "wswhiteboard", "assets");

function generatedAsset(name) {
  return fs.readFileSync(path.join(dashboardAssets, "generated", name), "utf8");
}

function assetSource(name) {
  if (name.startsWith("wb/")) {
    return fs.readFileSync(path.join(whiteboardAssets, name.slice(3)), "utf8").replace(/\r\n/g, "\n");
  }
  return fs.readFileSync(path.join(dashboardAssets, name), "utf8").replace(/\r\n/g, "\n");
}

function modelPickerScript() {
  return assetSource("wb/layout-phase.js") + "\n;\n" + generatedAsset("model-picker-classic.mjs");
}

function installModelPicker(ctx, opts = {}) {
  const win = ctx.window || ctx;
  const doc = ctx.document || ctx.doc;
  decorateWindow(win, doc, opts.classes || {});
  if (ctx.document || ctx.doc) {
    if (!ctx.Event && win.Event) ctx.Event = win.Event;
    if (!ctx.CustomEvent && win.CustomEvent) ctx.CustomEvent = win.CustomEvent;
    if (!ctx.AbortController && win.AbortController) ctx.AbortController = win.AbortController;
    if (!ctx.requestAnimationFrame && win.requestAnimationFrame) ctx.requestAnimationFrame = win.requestAnimationFrame;
    if (!ctx.cancelAnimationFrame && win.cancelAnimationFrame) ctx.cancelAnimationFrame = win.cancelAnimationFrame;
  }
  vm.runInContext(modelPickerScript(), ctx, { filename: "model-picker-classic.mjs" });
  return win.WsModelPicker;
}

// Install the document/window services the picker and its layout watcher use.
// Fixtures may supply their own classes; missing observers stay inert.
function decorateWindow(win, doc, classes = {}) {
  doc.defaultView = win;
  win.document = doc;
  if (!win.Node) win.Node = classes.Node || classes.Element;
  if (!win.Element) win.Element = classes.Element || classes.Node;
  if (!win.HTMLInputElement) win.HTMLInputElement = classes.HTMLInputElement || classes.Element || classes.Node;
  if (classes.Element) {
    if (!doc.createElement) doc.createElement = tag => new classes.Element(tag);
    if (!doc.documentElement) doc.documentElement = new classes.Element('html');
    if (!doc.body) doc.body = new classes.Element('body');
  }
  if (!doc.addEventListener) doc.addEventListener = () => {};
  if (!doc.removeEventListener) doc.removeEventListener = () => {};
  if (!doc.dispatchEvent) doc.dispatchEvent = () => true;
  if (!win.addEventListener) win.addEventListener = () => {};
  if (!win.removeEventListener) win.removeEventListener = () => {};
  if (!win.AbortController) win.AbortController = globalThis.AbortController;
  if (!win.performance) win.performance = { now: () => Date.now() };
  if (!win.innerWidth) win.innerWidth = 1024;
  if (!win.innerHeight) win.innerHeight = 768;
  if (!win.IntersectionObserver) win.IntersectionObserver = class { observe() {} disconnect() {} };
  if (!win.ResizeObserver) win.ResizeObserver = class { observe() {} disconnect() {} };
  if (!win.MutationObserver) win.MutationObserver = class { observe() {} disconnect() {} takeRecords() { return []; } };
  if (!win.requestAnimationFrame) {
    let frame = 0;
    const frames = new Map();
    win.requestAnimationFrame = fn => { const id = ++frame; frames.set(id, fn); return id; };
    win.cancelAnimationFrame = id => { frames.delete(id); };
  }
  if (!win.cancelAnimationFrame) win.cancelAnimationFrame = () => {};
  if (!win.Event) win.Event = class Event { constructor(type, init = {}) { this.type = type; this.bubbles = !!init.bubbles; this.defaultPrevented = false; } preventDefault() { this.defaultPrevented = true; } stopPropagation() {} };
  if (!win.CustomEvent) win.CustomEvent = win.Event;
  if (!win.getComputedStyle) win.getComputedStyle = el => ({ visibility: (el.style && el.style.visibility) || "visible", display: (el.style && el.style.display) || "block" });
  if (!win.addEventListener) win.addEventListener = () => {};
  if (!win.removeEventListener) win.removeEventListener = () => {};
  if (doc.documentElement) {
    if (!doc.documentElement.clientWidth) doc.documentElement.clientWidth = win.innerWidth;
    if (!doc.documentElement.clientHeight) doc.documentElement.clientHeight = win.innerHeight;
  }
  return win;
}

function flushScheduler(win) {
  for (let i = 0; i < 8 && win.wsLayoutScheduler; i++) {
    const pending = win.wsLayoutScheduler.pending();
    if (!pending.reads && !pending.writes && !pending.postReads && !pending.trailingWrites) break;
    win.wsLayoutScheduler.flush();
  }
}

function popupOf(doc) {
  const root = doc.body || doc.documentElement;
  return root.querySelector ? root.querySelector(".ws-model-pop") : null;
}

function optionsOf(popup) {
  return popup ? popup.querySelectorAll('.ws-model-option[role="option"]') : [];
}

module.exports = {
  generatedAsset, assetSource, modelPickerScript, installModelPicker,
  decorateWindow, flushScheduler, popupOf, optionsOf,
};
