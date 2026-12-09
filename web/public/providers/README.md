# Provider brand artwork

`qwen-logo.svg` and `deepseek-logo.svg` are the purple Qwen symbol and blue
DeepSeek whale from [LobeHub Icons](https://github.com/lobehub/lobe-icons),
retrieved on 2026-10-23:

- [Qwen color SVG](https://github.com/lobehub/lobe-icons/blob/master/packages/static-svg/icons/qwen-color.svg)
- [DeepSeek color SVG](https://github.com/lobehub/lobe-icons/blob/master/packages/static-svg/icons/deepseek-color.svg)

The Qwen mark uses the purple brand color `#615CED` instead of the upstream
file's blue fill; its geometry is unchanged.

`gemini-logo.svg`, `glm-logo.svg`, `minimax-logo.svg`, `mistral-logo.svg`,
`volcengine-logo.svg`, `doubao-logo.svg` and `hunyuan-logo.svg` are unchanged
color SVGs from the same library (`gemini-color`, `zhipu-color`,
`minimax-color`, `mistral-color`, `volcengine-color`, `doubao-color`,
`hunyuan-color`), retrieved on 2026-12-09 from
`@lobehub/icons-static-svg@1.107.0`. `zimage-logo.png` is the Z-Image mark the
user's model-hub console serves for the same model
(`frontend/overlay/web/src/assets/custom/z-image.png`). `worldline-logo.png` is
the World Line mark from the user's model-hub project
(`web/native/worldline-logo.png`, cut out from the black-background source and
scaled to 256 px on 2026-12-09). The Kimi and Grok (xAI) marks have no color
variant upstream, so their official geometry is inlined in `ProviderIcon.tsx`
with the brand accent (`#1783FF` for Kimi) and a theme-aware fill for the rest;
`localSpeech` uses the microphone geometry from Lucide.

These SVG files are distributed under the upstream MIT license, reproduced in
`lobe-icons-LICENSE`. Brand names and marks belong to their respective owners;
they identify the configured provider and do not imply endorsement.

Brand references: [Qwen](https://qwen.ai/), [DeepSeek](https://www.deepseek.com/).
The application serves these assets locally; displaying a provider does not
contact the brand sites or the icon library.

`codex-logo.svg` and `claudecode-logo.svg` identify the fixed native software
connections in node acceptance. Retrieved on 2026-10-23 from the same MIT-licensed
LobeHub Icons project (geometry unchanged, rendered as a theme-aware mask):

- [Codex SVG](https://github.com/lobehub/lobe-icons/blob/master/packages/static-svg/icons/codex.svg)
- [Claude Code SVG](https://github.com/lobehub/lobe-icons/blob/master/packages/static-svg/icons/claudecode.svg)

Software trademarks remain with OpenAI and Anthropic respectively. These marks
identify the selected software; they do not imply affiliation or endorsement.

`opencode-logo.svg` and `pi-logo.svg` are unchanged copies from the user's
code-strata reference application, whose agent identification artwork originates
from OpenDesign. Its Apache 2.0 license is reproduced in `open-design-LICENSE.txt`.
They identify the OpenCode and Pi CLI integrations; trademarks remain with their
respective owners. DeepSeek Harness reuses the existing DeepSeek vendor mark.
All five CLI marks are shared by the connection page and the node acceptance picker.
