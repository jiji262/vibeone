const WAILS_TEST_ORIGIN = "http://wails.localhost";
const isNodeTest = Boolean(globalThis.process?.versions?.node);

function noop() {}

function testElement() {
  return {
    style: {}, appendChild: noop, setAttribute: noop, closest: () => null,
    classList: { add: noop, remove: noop }, getAttribute: () => null,
  };
}

if (isNodeTest) {
  const testWindow = globalThis.window ?? {};
  globalThis.window = testWindow;
  Object.defineProperty(testWindow, "location", { configurable: true, value: new URL(WAILS_TEST_ORIGIN) });
  testWindow.addEventListener ??= noop;
  testWindow.removeEventListener ??= noop;
  testWindow.setInterval ??= () => 0;
  testWindow.clearInterval ??= noop;
  testWindow.getComputedStyle ??= () => ({ getPropertyValue: () => "", paddingLeft: "0", paddingTop: "0" });
  testWindow.getSelection ??= () => null;
  testWindow._wails ??= {};
  testWindow.wails ??= {};
  testWindow.wails.invoke ??= noop;
  const testDocument = globalThis.document ?? {};
  globalThis.document = testDocument;
  testDocument.addEventListener ??= noop;
  testDocument.removeEventListener ??= noop;
  testDocument.createElement ??= testElement;
  testDocument.elementFromPoint ??= () => null;
  testDocument.head ??= testElement();
  testDocument.head.addEventListener ??= noop;
  testDocument.head.removeEventListener ??= noop;
  testDocument.documentElement ??= testElement();
  testDocument.documentElement.addEventListener ??= noop;
  testDocument.documentElement.removeEventListener ??= noop;
  globalThis.MouseEvent ??= class { constructor() { this.buttons = 0; } };
  globalThis.HTMLInputElement ??= class {};
  globalThis.HTMLTextAreaElement ??= class {};
}

export { WAILS_TEST_ORIGIN };
