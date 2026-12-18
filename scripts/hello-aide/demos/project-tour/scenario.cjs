const { folders, extensions } = require("./views.cjs");
module.exports = [
  {
    title: "Explore the checkout",
    caption: "Start with a clean copy of the selected revision.",
    layout: [["shell"]],
    steps: [
      { pane: "shell", run: "git --no-pager log -1 --oneline" },
      { pane: "shell", run: "ls -1 | head -12" },
      { check: "revision" },
    ],
  },
  {
    title: "Map the project",
    caption: "The bars count tracked files under each top-level directory.",
    layout: [["shell", "folders"]],
    transition: "fade",
    steps: [
      { pane: "folders", script: folders },
      { pane: "folders", waitFor: "h1" },
      { check: "summary" },
    ],
  },
  {
    title: "Trace the changes",
    caption: "Compare recent commits with the mix of files in this checkout.",
    layout: [
      ["shell", "folders"],
      ["history", "types"],
    ],
    transition: "slide",
    hold: 3,
    steps: [
      { pane: "types", script: extensions },
      { pane: "history", run: "git --no-pager log -5 --oneline" },
      { check: "history" },
      { pane: "folders", scroll: 260, transition: "fade" },
    ],
  },
];
