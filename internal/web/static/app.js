// Copy buttons: one for a whole Markdown source, and one on each code block
// of a rendered document.
function setUpCopy(button, readText) {
  var label = button.textContent;
  var reset;
  button.addEventListener("click", async function () {
    var delay = 1500;
    try {
      await navigator.clipboard.writeText(readText());
      button.textContent = "コピーしました";
    } catch {
      button.textContent = "文字を選んでコピーしてください";
      delay = 2500;
    }
    clearTimeout(reset);
    reset = setTimeout(function () { button.textContent = label; }, delay);
  });
}
document.querySelectorAll("button.copy[data-copy]").forEach(function (button) {
  setUpCopy(button, function () {
    return document.querySelector(button.dataset.copy).textContent;
  });
});
document.querySelectorAll(".markdown pre").forEach(function (pre) {
  var button = document.createElement("button");
  button.type = "button";
  button.className = "copy on-code";
  button.textContent = "コピー";
  setUpCopy(button, function () {
    return (pre.querySelector("code") || pre).textContent;
  });
  var box = document.createElement("div");
  box.className = "code";
  pre.replaceWith(box);
  box.append(button, pre);
});

document.querySelectorAll("button[data-send-shortcut]").forEach(function (button) {
  var form = button.form;
  var text = form.elements.text;
  text.addEventListener("keydown", function (event) {
    // Some IMEs report the key that confirms a composition as key code 229.
    if (event.defaultPrevented || event.isComposing || event.keyCode === 229 ||
        event.key !== "Enter" || event.altKey || event.shiftKey ||
        event.metaKey === event.ctrlKey ||
        (event.ctrlKey && button.dataset.sendShortcut !== "meta-or-control")) return;
    event.preventDefault();
    if (!event.repeat) button.click();
  });
});

document.querySelectorAll("form[data-submit-once]").forEach(function (form) {
  var text = form.elements.text;
  var submitting = false;
  text.addEventListener("input", function () {
    text.setCustomValidity("");
  });
  form.addEventListener("submit", function (event) {
    if (submitting) {
      event.preventDefault();
      return;
    }
    if (!text.value.trim()) {
      event.preventDefault();
      text.setCustomValidity("依頼の文章を入力してください");
      text.reportValidity();
      return;
    }
    submitting = true;
  });
  // A restored page can submit again after the user goes back.
  window.addEventListener("pageshow", function (event) {
    if (event.persisted) submitting = false;
  });
});

// The chat follows new replies, and sends without leaving the page. Without
// this script, the form is posted and the page is shown again.
document.querySelectorAll("[data-chat-feed]").forEach(function (log) {
  var section = log.closest("section");
  var form = section.querySelector("form");
  var state = section.querySelector("[data-chat-state]");
  var tag = "";
  var timer;
  var running = false;
  var again = false;
  var sent = { text: "", id: "" };

  function atEnd() {
    return log.scrollHeight - log.scrollTop - log.clientHeight < 40;
  }
  function toEnd() {
    log.scrollTop = log.scrollHeight;
  }
  async function refresh() {
    if (running) {
      again = true;
      return;
    }
    running = true;
    clearTimeout(timer);
    try {
      var answer = await fetch(log.dataset.chatFeed, {
        headers: tag ? { "If-None-Match": tag } : {},
        cache: "no-store",
        redirect: "error",
      });
      if (answer.status === 200 && answer.headers.get("ETag")) {
        var follow = atEnd();
        log.innerHTML = await answer.text();
        tag = answer.headers.get("ETag");
        if (follow) toEnd();
      } else if (answer.status !== 304) {
        throw new Error();
      }
      if (state.dataset.lost) {
        delete state.dataset.lost;
        state.textContent = "";
      }
    } catch {
      state.dataset.lost = "1";
      state.textContent = "新しい返事を読めませんでした。つながらないときは、画面を読み直してください。";
    }
    running = false;
    if (again) {
      again = false;
      refresh();
    } else if (!document.hidden) {
      timer = setTimeout(refresh, 4000);
    }
  }
  document.addEventListener("visibilitychange", function () {
    if (!document.hidden) refresh();
  });

  var text = form.elements.text;
  var button = form.querySelector("button");
  form.addEventListener("submit", async function (event) {
    event.preventDefault();
    if (button.disabled) return;
    var words = text.value;
    if (!words.trim()) return;
    if (sent.text !== words) {
      // The same words keep their name, so that a second try is received once.
      sent = { text: words, id: "chat-" + Date.now().toString(36) + "-" + Math.random().toString(36).slice(2, 12).padEnd(10, "0") };
    }
    button.disabled = true;
    state.textContent = "";
    try {
      var answer = await fetch(form.action, {
        method: "POST",
        body: new URLSearchParams({ text: words, id: sent.id, async: "1" }),
        redirect: "error",
      });
      if (answer.status !== 204) throw new Error();
      sent = { text: "", id: "" };
      if (text.value === words) text.value = "";
      toEnd();
      await refresh();
      toEnd();
    } catch {
      state.textContent = "送れたか確かめられませんでした。同じ文のまま、もう1度送ってください。";
    }
    button.disabled = false;
  });

  toEnd();
  refresh();
});

// The screen of the browser on the page "ブラウザー". On a narrow screen such
// as a phone's, the frame is laid out as wide as the box gets on a computer
// and scaled down, so windows sized there show whole, and taps still land
// where they look: the browser maps them into the frame. "等倍" lays it out
// at the size of the box instead.
document.querySelectorAll(".browser-frame").forEach(function (box) {
  var desktopWidth = 1080, narrowBelow = 900;
  var frame = box.querySelector("iframe");
  var buttons = document.querySelectorAll("button[data-browser-fit]");
  var mode = "fit";
  try {
    mode = localStorage.getItem("browser-fit") || mode;
  } catch {}
  function layOut() {
    var width = box.clientWidth;
    var scale = mode === "fit" && width < narrowBelow ? width / desktopWidth : 1;
    frame.style.width = width / scale + "px";
    frame.style.height = box.clientHeight / scale + "px";
    frame.style.transform = scale < 1 ? "scale(" + scale + ")" : "";
    buttons.forEach(function (button) {
      button.setAttribute("aria-pressed", String(button.dataset.browserFit === mode));
    });
  }
  buttons.forEach(function (button) {
    button.addEventListener("click", function () {
      mode = button.dataset.browserFit;
      try {
        localStorage.setItem("browser-fit", mode);
      } catch {}
      layOut();
    });
  });
  new ResizeObserver(layOut).observe(box);
});
