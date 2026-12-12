import { exercisePresentation } from "./presentation.mjs";
import { exerciseThought } from "./thought.mjs";
import { exerciseVisual } from "./visual.mjs";
import { exerciseVideo } from "./video.mjs";

const scenarios = new Map([
  ["presentation-workshop", exercisePresentation],
  ["thought-workshop", exerciseThought],
  ["visual-workshop", exerciseVisual],
  ["video-editor", exerciseVideo],
]);

export async function exerciseEditor(application, options) {
  const exercise = scenarios.get(application);
  if (!exercise) throw Error("Unsupported editor: " + application);
  await exercise(options);
}

// The thought scenario remains inside the active note. Other scenarios
// finish on a narrow project list, so reopen the exact saved editor.
export async function reopenEditor(application, options) {
  const { page, steps } = options;
  await exerciseEditor(application, { ...options, content: true });
  if (application !== "thought-workshop") {
    const target = steps.find((step) => step.editorURL || step.projectURL);
    await page.goto(target.editorURL || target.projectURL, { waitUntil: "domcontentloaded" });
  }
  await page.setViewportSize({ width: 1440, height: 1000 });
}
