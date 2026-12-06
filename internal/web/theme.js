/* 主题引导：在样式表之前执行，避免刷新时先闪一下默认主题。
 *
 * 主题值：q（Q 版）/ minimal（简约）/ dark（暗黑）
 * 只做两件事：把 data-theme 挂到 <html>，并同步 theme-color / favicon。
 * 其余 UI 与下拉框的同步在 app.js 里完成。
 */
(function () {
  "use strict";
  var KEY = "qclip.theme";
  var THEMES = ["q", "minimal", "dark"];
  var theme = "q";
  try {
    var saved = localStorage.getItem(KEY);
    if (saved && THEMES.indexOf(saved) >= 0) theme = saved;
  } catch (e) { /* 隐私模式 / 禁用 storage 时用默认值 */ }

  document.documentElement.setAttribute("data-theme", theme);

  var colors = { q: "#7c6bff", minimal: "#f7f7f5", dark: "#14121b" };
  var meta = document.querySelector('meta[name="theme-color"]');
  if (meta) meta.setAttribute("content", colors[theme] || colors.q);

  var logo = theme === "minimal" ? "/logo-minimal.svg" : "/logo.svg";
  var favicon = document.getElementById("favicon");
  if (favicon) favicon.setAttribute("href", logo);
  var apple = document.getElementById("appleIcon");
  if (apple) apple.setAttribute("href", logo);

  // DOM 解析完就把 logo 换掉；app.js 还会再同步一次下拉框和 logo。
  document.addEventListener("DOMContentLoaded", function () {
    var images = document.querySelectorAll("img[data-logo]");
    for (var i = 0; i < images.length; i++) images[i].setAttribute("src", logo);
  });
})();
