// Sets the theme before the first paint, so a dark screen never flashes
// white. It is a file of its own because the page allows no inline script.
// src/lib/theme.ts takes over once the app runs.
(function () {
  var choice = null
  try {
    choice = localStorage.getItem("cortex.theme")
  } catch (e) {
    // storage can be blocked: follow the system
  }
  var dark = choice === "dark" || (choice !== "light" && matchMedia("(prefers-color-scheme: dark)").matches)
  document.documentElement.classList.toggle("dark", dark)
})()
