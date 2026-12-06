import assert from "node:assert/strict";
import test from "node:test";

class FakeElement {
  constructor(tag = "div") {
    this.tagName = tag;
    this.attributes = new Map();
    this.listeners = new Map();
    this.hidden = false;
    this.value = "";
    this.style = {};
  }
  getAttribute(key) {
    return this.attributes.get(key) ?? null;
  }
  setAttribute(key, value) {
    this.attributes.set(key, String(value));
  }
  addEventListener(type, handler) {
    if (!this.listeners.has(type)) this.listeners.set(type, []);
    this.listeners.get(type).push(handler);
  }
  removeEventListener(type, handler) {
    this.listeners.set(type, (this.listeners.get(type) || []).filter((entry) => entry !== handler));
  }
}

globalThis.HTMLElement = FakeElement;
globalThis.document = {
  hidden: false,
  addEventListener() {},
  removeEventListener() {},
};
globalThis.window = {
  addEventListener() {},
  removeEventListener() {},
  matchMedia: () => ({ matches: true }),
};

const { UIMessages } = await import("../../internal/ui/static/scripts/ui/messages.js");
const { UIEncryptedChat } = await import("../../internal/ui/static/scripts/ui/encrypted-chat.js");

function keydownHandler(input) {
  const handlers = input.listeners.get("keydown") || [];
  assert.equal(handlers.length, 1);
  return handlers[0];
}

test("messages skip Enter submission while an IME is composing", () => {
  const widget = new UIMessages();
  widget.setAttribute("conversation-id", "42");
  widget.setAttribute("last-id", "0");
  const list = new FakeElement("ul");
  const status = new FakeElement("p");
  const textarea = new FakeElement("textarea");
  const form = new FakeElement("form");
  form.querySelector = (selector) => selector === "textarea" ? textarea : null;
  let submits = 0;
  form.requestSubmit = () => { submits++; };
  form.submit = () => { submits++; };
  widget.querySelector = (selector) => ({
    "[data-message-list]": list,
    "[data-message-form]": form,
    "[data-chat-status]": status,
  })[selector] ?? null;
  widget.markRead = () => {};
  widget.scrollToBottom = () => {};
  widget.schedule = () => {};
  widget.connectedCallback();

  const keydown = keydownHandler(textarea);
  let prevented = false;
  keydown({ key: "Enter", shiftKey: false, isComposing: true, keyCode: 13, preventDefault() { prevented = true; } });
  keydown({ key: "Enter", shiftKey: false, isComposing: false, keyCode: 229, preventDefault() { prevented = true; } });
  assert.equal(submits, 0);
  assert.equal(prevented, false);

  keydown({ key: "Enter", shiftKey: false, isComposing: false, keyCode: 13, preventDefault() { prevented = true; } });
  assert.equal(submits, 1);
  assert.equal(prevented, true);
  widget.disconnectedCallback();
});

test("encrypted chat skip Enter submission while an IME is composing", () => {
  const chat = new UIEncryptedChat();
  chat.setAttribute("user-id", "7");
  chat.setAttribute("conversation-id", "3");
  chat.task = () => {};
  const enroll = new FakeElement("button");
  const status = new FakeElement("p");
  const input = new FakeElement("textarea");
  const compose = new FakeElement("form");
  let submits = 0;
  compose.requestSubmit = () => { submits++; };
  compose.submit = () => { submits++; };
  chat.querySelector = (selector) => ({
    "[data-enroll]": enroll,
    "[data-encrypted-status]": status,
    "[data-encrypted-compose]": compose,
    "#encrypted-body": input,
  })[selector] ?? null;
  chat.querySelectorAll = () => [];
  chat.connectedCallback();

  const keydown = keydownHandler(input);
  let prevented = false;
  keydown({ key: "Enter", shiftKey: false, isComposing: true, keyCode: 13, preventDefault() { prevented = true; } });
  keydown({ key: "Enter", shiftKey: false, isComposing: false, keyCode: 229, preventDefault() { prevented = true; } });
  assert.equal(submits, 0);
  assert.equal(prevented, false);

  keydown({ key: "Enter", shiftKey: false, isComposing: false, keyCode: 13, preventDefault() { prevented = true; } });
  assert.equal(submits, 1);
  assert.equal(prevented, true);
  chat.disconnectedCallback();
});
