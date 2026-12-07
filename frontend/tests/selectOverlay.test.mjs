import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { createRequire } from "node:module";
import "./wailsSetup.mjs";
import { mount } from "./vueMount.mjs";

const { nextTick } = await import("vue");
const { default: Select } = await import("../src/components/ui/Select.vue");
const { default: Drawer } = await import("../src/components/ui/Drawer.vue");
const require = createRequire(import.meta.url);
const resolveConfig = require("tailwindcss/resolveConfig");
const tailwind = resolveConfig(require("../tailwind.config.cjs"));
const selectSource = readFileSync(new URL("../src/components/ui/Select.vue", import.meta.url), "utf8");
const drawerSource = readFileSync(new URL("../src/components/ui/Drawer.vue", import.meta.url), "utf8");

function zIndexOf(classes) {
  const match = classes.match(/(?:^|\s)z-(?:\[(\d+)\]|(\d+))(?=\s|$)/);
  assert.ok(match, `Missing stacking layer in ${classes}`);
  const value = match[1] ?? tailwind.theme.zIndex[match[2]];
  assert.ok(Number.isFinite(Number(value)), `Unresolved stacking layer in ${classes}`);
  return Number(value);
}

function findNode(node, predicate) {
  if (predicate(node)) return node;
  for (const child of node.children) {
    const found = findNode(child, predicate);
    if (found) return found;
  }
  return null;
}

function escapeEvent() {
  return {
    key: "Escape",
    defaultPrevented: false,
    propagationStopped: false,
    preventDefault() { this.defaultPrevented = true; },
    stopPropagation() { this.propagationStopped = true; },
  };
}

test("body-teleported Select menus stack above the drawer and its backdrop", () => {
  const menuClasses = selectSource.match(/ref="menuRef"\s+class="([^"]+)"/)?.[1];
  assert.ok(menuClasses);
  assert.match(selectSource, /<Teleport to="body">/);
  const drawerLayers = [...drawerSource.matchAll(/class="([^"]*\bz-(?:\d+|\[\d+\])[^\"]*)"/g)];
  assert.equal(drawerLayers.length, 2);
  for (const [, classes] of drawerLayers) {
    assert.ok(zIndexOf(menuClasses) > zIndexOf(classes), "Select must not be hidden behind Drawer");
  }
});

test("Select constrains the list's scroll area rather than clipping long option lists", () => {
  const menuClasses = selectSource.match(/ref="menuRef"\s+class="([^"]+)"/)?.[1];
  const listClasses = selectSource.match(/<ul role="listbox" class="([^"]+)"/)?.[1];
  assert.match(menuClasses, /\bflex flex-col\b/);
  assert.match(listClasses, /\bmin-h-0\b/);
  assert.match(listClasses, /\boverflow-y-auto\b/);
  assert.match(selectSource, /computePosition\(buttonRef\.value, menuRef\.value, \{\s*strategy: "fixed"/);
});

test("Escape consumed by the open trigger closes only Select; a second Escape is left to Drawer", async (t) => {
  let blurs = 0;
  const { root, unmount } = mount(Select, {
    modelValue: "medium",
    options: ["low", "medium", "high"],
    onBlur: () => { blurs += 1; },
  });
  t.after(unmount);
  const button = findNode(root, (node) => node.tag === "button");
  button.props.onClick();
  // Close in the same tick, before this DOM-free renderer mounts Floating UI's menu.
  const firstEscape = escapeEvent();
  button.props.onKeydown(firstEscape);
  await nextTick();
  assert.equal(button.props["aria-expanded"], false);
  assert.equal(blurs, 1);
  assert.equal(firstEscape.defaultPrevented, true);
  assert.equal(firstEscape.propagationStopped, true);

  const secondEscape = escapeEvent();
  button.props.onKeydown(secondEscape);
  assert.equal(secondEscape.defaultPrevented, false);
  assert.equal(secondEscape.propagationStopped, false);
});

test("both trigger and option Escape handlers stop propagation when dismissing Select", () => {
  const handlers = [...selectSource.matchAll(/case "Escape":([\s\S]*?)break;/g)];
  assert.equal(handlers.length, 2);
  for (const [, body] of handlers) {
    assert.match(body, /event\.preventDefault\(\);\s*event\.stopPropagation\(\);\s*closeMenu\(/);
  }
});

test("Drawer ignores Escape already consumed by a nested control", (t) => {
  const add = window.addEventListener;
  const remove = window.removeEventListener;
  let listener;
  let unmount;
  window.addEventListener = (name, handler) => {
    if (name === "keydown") listener = handler;
  };
  window.removeEventListener = () => {};
  t.after(() => {
    unmount?.();
    window.addEventListener = add;
    window.removeEventListener = remove;
  });

  let closes = 0;
  ({ unmount } = mount(Drawer, { visible: true, onClose: () => { closes += 1; } }));
  assert.equal(typeof listener, "function");
  listener({ key: "Escape", defaultPrevented: true });
  listener({ key: "Enter", defaultPrevented: false });
  assert.equal(closes, 0);
  listener({ key: "Escape", defaultPrevented: false });
  assert.equal(closes, 1);
});