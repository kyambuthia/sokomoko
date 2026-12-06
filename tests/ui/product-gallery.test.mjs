import assert from "node:assert/strict";
import test from "node:test";

class FakeHTMLElement {
  constructor(tag = "div") {
    this.tagName = tag.toUpperCase();
    this.attributes = new Map();
    this.classes = new Set();
    this.children = [];
    this.parentNode = null;
    this.listeners = new Map();
    this.focusCount = 0;
    this.src = "";
    this.alt = "";
  }

  setAttribute(name, value) {
    const text = String(value);
    this.attributes.set(name, text);
    if (name === "class") this.classes = new Set(text.split(/\s+/).filter(Boolean));
    if (name === "src") this.src = text;
    if (name === "alt") this.alt = text;
  }

  getAttribute(name) {
    return this.attributes.has(name) ? this.attributes.get(name) : null;
  }

  removeAttribute(name) {
    this.attributes.delete(name);
    if (name === "src") this.src = "";
    if (name === "alt") this.alt = "";
  }

  hasAttribute(name) {
    return this.attributes.has(name);
  }

  get classList() {
    return {
      contains: (name) => this.classes.has(name),
      add: (...names) => names.forEach((name) => this.classes.add(name)),
    };
  }

  append(...nodes) {
    for (const node of nodes) {
      node.parentNode = this;
      this.children.push(node);
    }
    return this;
  }

  matches(selector) {
    if (selector.startsWith(".")) return this.classes.has(selector.slice(1));
    if (selector.startsWith("[")) {
      const [name, value] = selector.slice(1, -1).split("=");
      if (!this.attributes.has(name)) return false;
      return value === undefined || this.attributes.get(name) === value.replace(/^["']|["']$/g, "");
    }
    return this.tagName === selector.toUpperCase();
  }

  closest(selector) {
    let node = this;
    while (node) {
      if (typeof node.matches === "function" && node.matches(selector)) return node;
      node = node.parentNode;
    }
    return null;
  }

  descendants() {
    const found = [];
    const walk = (node) => {
      for (const child of node.children) {
        found.push(child);
        walk(child);
      }
    };
    walk(this);
    return found;
  }

  querySelectorAll(selector) {
    return this.descendants().filter((node) => node.matches(selector));
  }

  querySelector(selector) {
    const parts = selector.trim().split(/\s+/);
    if (parts.length === 1) return this.querySelectorAll(parts[0])[0] || null;
    for (const node of this.descendants()) {
      if (!node.matches(parts[0])) continue;
      const found = node.querySelector(parts.slice(1).join(" "));
      if (found) return found;
    }
    return null;
  }

  addEventListener(type, handler) {
    if (!this.listeners.has(type)) this.listeners.set(type, []);
    this.listeners.get(type).push(handler);
  }

  removeEventListener(type, handler) {
    this.listeners.set(type, (this.listeners.get(type) || []).filter((entry) => entry !== handler));
  }

  dispatchEvent(event) {
    if (!event.target) event.target = this;
    let node = this;
    while (node) {
      event.currentTarget = node;
      for (const handler of [...(node.listeners.get(event.type) || [])]) {
        handler.call(node, event);
      }
      if (event.cancelBubble) break;
      node = node.parentNode;
    }
    return !event.defaultPrevented;
  }

  focus() {
    this.focusCount++;
  }
}

globalThis.HTMLElement = FakeHTMLElement;
const { UIProductGallery } = await import("../../internal/ui/static/scripts/ui/product-gallery.js");

function thumbnail(src, alt, current = false) {
  const item = new FakeHTMLElement("li");
  const link = new FakeHTMLElement("a");
  link.setAttribute("class", "detail__thumb");
  link.setAttribute("href", src);
  link.setAttribute("aria-label", `View ${alt}`);
  if (current) link.setAttribute("aria-current", "true");
  const image = new FakeHTMLElement("img");
  image.setAttribute("src", src);
  image.setAttribute("alt", alt);
  link.append(image);
  item.append(link);
  return link;
}

function gallerySetup({ heroHook = true } = {}) {
  const gallery = new UIProductGallery();
  gallery.setAttribute("class", "detail__media-wrap");

  const media = new FakeHTMLElement("div");
  media.setAttribute("class", "detail__media");
  const hero = new FakeHTMLElement("img");
  if (heroHook) hero.setAttribute("data-gallery-hero", "");
  hero.setAttribute("src", "/media/front");
  hero.setAttribute("alt", "Front view");
  media.append(hero);

  const list = new FakeHTMLElement("ul");
  list.setAttribute("class", "detail__thumbs");
  const thumbs = [
    thumbnail("/media/front", "Front view", true),
    thumbnail("/media/side", "Side view"),
    thumbnail("/media/back", "Back view"),
  ];
  for (const thumb of thumbs) list.append(thumb.parentNode);

  gallery.append(media, list);
  gallery.connectedCallback();
  return { gallery, hero, thumbs };
}

function clickEvent(target, overrides = {}) {
  const event = {
    type: "click",
    target,
    button: 0,
    ctrlKey: false,
    metaKey: false,
    shiftKey: false,
    altKey: false,
    defaultPrevented: false,
    preventDefault() { this.defaultPrevented = true; },
  };
  return Object.assign(event, overrides);
}

function keyEvent(target, key) {
  const event = clickEvent(target);
  event.type = "keydown";
  event.key = key;
  return event;
}

test("clicking a thumbnail swaps the hero image, alt text and current marker", () => {
  const { hero, thumbs } = gallerySetup();

  const event = clickEvent(thumbs[1].querySelector("img"));
  thumbs[1].dispatchEvent(event);

  assert.equal(event.defaultPrevented, true);
  assert.equal(hero.getAttribute("src"), "/media/side");
  assert.equal(hero.src, "/media/side");
  assert.equal(hero.getAttribute("alt"), "Side view");
  assert.equal(hero.alt, "Side view");
  assert.equal(thumbs[0].hasAttribute("aria-current"), false);
  assert.equal(thumbs[1].getAttribute("aria-current"), "true");
  assert.equal(thumbs[2].hasAttribute("aria-current"), false);
});

test("a hero without the data hook is still enhanced", () => {
  const { hero, thumbs } = gallerySetup({ heroHook: false });
  const event = clickEvent(thumbs[2].querySelector("img"));
  thumbs[2].dispatchEvent(event);

  assert.equal(event.defaultPrevented, true);
  assert.equal(hero.getAttribute("src"), "/media/back");
  assert.equal(hero.getAttribute("alt"), "Back view");
});

for (const modifier of ["ctrlKey", "metaKey", "shiftKey", "altKey"]) {
  test(`${modifier} opens the thumbnail link instead of hijacking the click`, () => {
    const { hero, thumbs } = gallerySetup();
    const event = clickEvent(thumbs[1].querySelector("img"), { [modifier]: true });
    thumbs[1].dispatchEvent(event);

    assert.equal(event.defaultPrevented, false);
    assert.equal(hero.getAttribute("src"), "/media/front");
    assert.equal(hero.getAttribute("alt"), "Front view");
    assert.equal(thumbs[0].getAttribute("aria-current"), "true");
    assert.equal(thumbs[1].hasAttribute("aria-current"), false);
  });
}

test("ArrowRight and ArrowLeft move the active thumbnail and focus it", () => {
  const { gallery, hero, thumbs } = gallerySetup();

  const right = keyEvent(thumbs[0], "ArrowRight");
  thumbs[0].dispatchEvent(right);
  assert.equal(right.defaultPrevented, true);
  assert.equal(hero.getAttribute("src"), "/media/side");
  assert.equal(hero.getAttribute("alt"), "Side view");
  assert.equal(thumbs[1].getAttribute("aria-current"), "true");
  assert.equal(thumbs[1].focusCount, 1);

  const left = keyEvent(thumbs[1], "ArrowLeft");
  thumbs[1].dispatchEvent(left);
  assert.equal(left.defaultPrevented, true);
  assert.equal(hero.getAttribute("src"), "/media/front");
  assert.equal(thumbs[0].getAttribute("aria-current"), "true");
  assert.equal(thumbs[0].focusCount, 1);
});

test("arrow navigation wraps at the ends of the strip", () => {
  const { hero, thumbs } = gallerySetup();

  thumbs[2].dispatchEvent(keyEvent(thumbs[2], "ArrowRight"));
  assert.equal(hero.getAttribute("src"), "/media/front");
  assert.equal(thumbs[0].getAttribute("aria-current"), "true");
  assert.equal(thumbs[0].focusCount, 1);

  thumbs[0].dispatchEvent(keyEvent(thumbs[0], "ArrowLeft"));
  assert.equal(hero.getAttribute("src"), "/media/back");
  assert.equal(thumbs[2].getAttribute("aria-current"), "true");
  assert.equal(thumbs[2].focusCount, 1);
});

test("Home and End jump to the first and last thumbnails", () => {
  const { hero, thumbs } = gallerySetup();

  const end = keyEvent(thumbs[0], "End");
  thumbs[0].dispatchEvent(end);
  assert.equal(end.defaultPrevented, true);
  assert.equal(hero.getAttribute("src"), "/media/back");
  assert.equal(thumbs[2].getAttribute("aria-current"), "true");
  assert.equal(thumbs[2].focusCount, 1);

  const home = keyEvent(thumbs[2], "Home");
  thumbs[2].dispatchEvent(home);
  assert.equal(home.defaultPrevented, true);
  assert.equal(hero.getAttribute("src"), "/media/front");
  assert.equal(thumbs[0].getAttribute("aria-current"), "true");
  assert.equal(thumbs[0].focusCount, 1);
});

test("unhandled keys leave the gallery alone", () => {
  const { hero, thumbs } = gallerySetup();
  const event = keyEvent(thumbs[0], "Enter");
  thumbs[0].dispatchEvent(event);

  assert.equal(event.defaultPrevented, false);
  assert.equal(hero.getAttribute("src"), "/media/front");
  assert.equal(thumbs[0].focusCount, 0);
});

test("disconnect removes click and keyboard listeners", () => {
  const { gallery, hero, thumbs } = gallerySetup();
  gallery.disconnectedCallback();

  const click = clickEvent(thumbs[1].querySelector("img"));
  thumbs[1].dispatchEvent(click);
  assert.equal(click.defaultPrevented, false);
  assert.equal(hero.getAttribute("src"), "/media/front");
  assert.equal(thumbs[0].getAttribute("aria-current"), "true");

  const key = keyEvent(thumbs[0], "End");
  thumbs[0].dispatchEvent(key);
  assert.equal(key.defaultPrevented, false);
  assert.equal(hero.getAttribute("src"), "/media/front");
  assert.equal(thumbs[2].focusCount, 0);
});
