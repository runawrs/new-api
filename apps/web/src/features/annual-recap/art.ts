/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.

For commercial licensing, please contact support@quantumnous.com
*/
// Static artwork. Both roots are isolated from the dashboard theme.
export const style = `<style>
    :host {
      --bg-canvas: #141318;
      --glass-bar: rgba(24, 24, 29, 0.78);
      --glass-card: rgba(26, 26, 32, 0.68);
      --glass-border: rgba(255, 255, 255, 0.11);
      --glass-border-strong: rgba(255, 255, 255, 0.22);
      --space-void: #070a11;
      --ink-primary: #f4f7ff;
      --ink-secondary: rgba(226, 234, 248, 0.72);
      --ink-muted: rgba(206, 220, 245, 0.44);
      --font-sans: "Inter", -apple-system, BlinkMacSystemFont, "PingFang SC", "Hiragino Sans GB", "Microsoft YaHei", sans-serif;
    }

    * {
      margin: 0;
      padding: 0;
      box-sizing: border-box;
      -webkit-tap-highlight-color: transparent;
    }

    .entry-16x9 {
      position: relative;
      height: 36px;
      aspect-ratio: 16 / 9;
      width: 64px;
      border-radius: 9px;
      background:
        radial-gradient(90% 90% at 24% 22%, rgba(255, 255, 255, 0.09) 0%, transparent 65%),
        linear-gradient(145deg, #0b101b 0%, #05070c 100%);
      border: 1px solid rgba(255, 255, 255, 0.2);
      box-shadow:
        0 4px 14px rgba(0, 0, 0, 0.45),
        inset 0 1px 0 rgba(255, 255, 255, 0.14);
      cursor: pointer;
      overflow: hidden;
      display: flex;
      align-items: center;
      justify-content: center;
      gap: 4px;
      padding: 0 5px;
      outline: none;
      transform-origin: center center;
      transition:
        border-color 0.24s ease,
        transform 0.24s cubic-bezier(0.22, 1, 0.36, 1),
        box-shadow 0.24s ease,
        opacity 0.22s ease;
    }

    .entry-16x9:hover {
      border-color: rgba(255, 255, 255, 0.42);
      box-shadow:
        0 6px 18px rgba(0, 0, 0, 0.52),
        0 0 14px rgba(215, 232, 255, 0.14),
        inset 0 1px 0 rgba(255, 255, 255, 0.24);
      transform: translateY(-1px);
    }

    .entry-16x9:active {
      transform: scale(0.95);
    }

    /* 弹窗打开期间让顶栏入口进入静默占位态，收起落位时显形并触发回弹 */
    .entry-16x9.is-hidden-slot {
      opacity: 0;
      pointer-events: none;
    }

    .entry-16x9.dock-bounce {
      animation: entryDockBounce 0.46s cubic-bezier(0.22, 1.4, 0.36, 1);
    }

    @keyframes entryDockBounce {
      0%   { transform: scale(0.9); }
      45%  { transform: scale(1.07); }
      75%  { transform: scale(0.98); }
      100% { transform: scale(1); }
    }

    /* 落位扫光 */
    .entry-16x9::after {
      content: "";
      position: absolute;
      inset: -40% -70%;
      background: linear-gradient(
        108deg,
        transparent 38%,
        rgba(255, 255, 255, 0.34) 50%,
        transparent 62%
      );
      transform: translateX(-110%);
      pointer-events: none;
    }

    .entry-16x9.sheen::after {
      animation: entrySheen 0.72s cubic-bezier(0.22, 1, 0.36, 1);
    }

    @keyframes entrySheen {
      0%   { transform: translateX(-110%); }
      100% { transform: translateX(115%); }
    }

    .entry-star {
      position: absolute;
      top: 4px;
      right: 5px;
      width: 9px;
      height: 9px;
      opacity: 0.88;
      pointer-events: none;
      animation: starTwinkle 2.8s ease-in-out infinite;
    }

    .entry-dot {
      position: absolute;
      bottom: 6px;
      left: 6px;
      width: 2px;
      height: 2px;
      border-radius: 50%;
      background: rgba(255, 255, 255, 0.55);
      pointer-events: none;
    }

    .entry-gift-mini {
      width: 22px;
      height: 22px;
      flex-shrink: 0;
      filter: drop-shadow(0 3px 6px rgba(0, 0, 0, 0.55));
    }

    .entry-mini-label {
      font-size: 9.5px;
      font-weight: 500;
      letter-spacing: 0.04em;
      color: rgba(244, 247, 255, 0.86);
      line-height: 1;
      white-space: nowrap;
    }
    .modal-backdrop {
      position: fixed;
      inset: 0;
      z-index: 100040;
      background: rgba(5, 7, 12, 0.66);
      backdrop-filter: blur(10px);
      -webkit-backdrop-filter: blur(10px);
      display: flex;
      align-items: center;
      justify-content: center;
      padding: 24px;
      opacity: 1;
      transition: opacity 0.34s ease;
    }

    .modal-backdrop.is-closed {
      opacity: 0;
      pointer-events: none;
    }

    /* 严格 3:4 比例弹窗卡片 */
    .reward-modal {
      position: relative;
      width: min(82vw, 336px);
      aspect-ratio: 3 / 4;
      border-radius: 22px;
      background:
        radial-gradient(85% 60% at 50% 24%, rgba(219, 232, 255, 0.09) 0%, transparent 72%),
        linear-gradient(175deg, #0b101b 0%, #06080f 60%, #05070c 100%);
      border: 1px solid rgba(255, 255, 255, 0.16);
      box-shadow:
        0 28px 68px rgba(0, 0, 0, 0.68),
        inset 0 1px 0 rgba(255, 255, 255, 0.16);
      overflow: hidden;
      display: flex;
      flex-direction: column;
      align-items: center;
      justify-content: space-between;
      padding: 22px 24px 24px;
      text-align: center;
      will-change: transform, opacity, border-radius;
      transform-origin: center center;
    }

    /* 弹窗内极克制的深空微星与 0° 纯白十字星芒 */
    .modal-stars {
      position: absolute;
      inset: 0;
      pointer-events: none;
      overflow: hidden;
    }

    .modal-cross-star {
      position: absolute;
      top: 13%;
      left: 15%;
      width: 24px;
      height: 24px;
      opacity: 0.9;
      animation: starTwinkle 3.2s ease-in-out infinite;
    }

    .modal-cross-star.sm {
      top: 24%;
      left: auto;
      right: 16%;
      width: 13px;
      height: 13px;
      opacity: 0.62;
      animation-delay: 1.1s;
    }

    .modal-dot {
      position: absolute;
      width: 2px;
      height: 2px;
      border-radius: 50%;
      background: rgba(235, 243, 255, 0.55);
    }

    @keyframes starTwinkle {
      0%, 100% { opacity: 0.55; transform: scale(0.92); }
      50%      { opacity: 1; transform: scale(1.06); }
    }

    .modal-close-btn {
      position: absolute;
      top: 14px;
      right: 14px;
      z-index: 3;
      width: 32px;
      height: 32px;
      border-radius: 50%;
      background: rgba(255, 255, 255, 0.05);
      border: 1px solid rgba(255, 255, 255, 0.14);
      color: var(--ink-secondary);
      display: flex;
      align-items: center;
      justify-content: center;
      cursor: pointer;
      transition: background 0.2s ease, color 0.2s ease, border-color 0.2s ease, transform 0.2s ease;
    }

    .modal-close-btn:hover {
      background: rgba(255, 255, 255, 0.12);
      border-color: rgba(255, 255, 255, 0.3);
      color: #ffffff;
    }

    .modal-close-btn:active {
      transform: scale(0.92);
    }

    .modal-body {
      position: relative;
      z-index: 2;
      width: 100%;
      flex: 1;
      display: flex;
      flex-direction: column;
      align-items: center;
      justify-content: center;
      padding-top: 14px;
      transition: opacity 0.2s ease;
    }

    .modal-kicker {
      font-size: 11px;
      letter-spacing: 0.24em;
      color: var(--ink-muted);
      margin-bottom: 10px;
    }

    .modal-title {
      font-size: 24px;
      font-weight: 600;
      letter-spacing: 0.08em;
      color: var(--ink-primary);
      margin-bottom: 8px;
    }

    .modal-desc {
      font-size: 13px;
      line-height: 1.75;
      color: var(--ink-secondary);
      max-width: 224px;
    }

    /* 礼盒视觉焦点（全场仅礼盒保留克制的朱漆红 + 哑光香槟金丝带） */
    .modal-gift-stage {
      position: relative;
      margin: 22px 0 8px;
      width: 128px;
      height: 128px;
      display: flex;
      align-items: center;
      justify-content: center;
    }

    .modal-gift-aura {
      position: absolute;
      inset: 10px;
      border-radius: 50%;
      background: radial-gradient(circle, rgba(226, 238, 255, 0.14) 0%, transparent 70%);
      pointer-events: none;
    }

    .modal-gift-svg {
      position: relative;
      width: 118px;
      height: 118px;
      filter: drop-shadow(0 16px 28px rgba(0, 0, 0, 0.65));
      animation: giftHoverFloat 3.6s ease-in-out infinite;
    }

    .modal-gift-svg.pulse {
      animation: giftClickPulse 0.42s cubic-bezier(0.22, 1.4, 0.36, 1);
    }

    @keyframes giftHoverFloat {
      0%, 100% { transform: translateY(0); }
      50%      { transform: translateY(-5px); }
    }

    @keyframes giftClickPulse {
      0%   { transform: scale(1); }
      45%  { transform: scale(1.1); }
      100% { transform: scale(1); }
    }

    .modal-footer {
      position: relative;
      z-index: 2;
      width: 100%;
      display: flex;
      flex-direction: column;
      align-items: center;
      gap: 10px;
      transition: opacity 0.2s ease;
    }

    .primary-btn {
      width: 100%;
      height: 44px;
      border-radius: 999px;
      background: rgba(255, 255, 255, 0.94);
      border: 1px solid rgba(255, 255, 255, 0.96);
      color: #090c14;
      font-family: var(--font-sans);
      font-size: 14px;
      font-weight: 600;
      letter-spacing: 0.12em;
      cursor: pointer;
      box-shadow: 0 8px 24px rgba(255, 255, 255, 0.12);
      transition: transform 0.2s ease, background 0.2s ease, box-shadow 0.2s ease;
    }

    .primary-btn:hover {
      background: #ffffff;
      box-shadow: 0 10px 28px rgba(255, 255, 255, 0.2);
    }

    .primary-btn:active {
      transform: scale(0.97);
    }

    .dismiss-link {
      background: transparent;
      border: none;
      color: var(--ink-muted);
      font-family: var(--font-sans);
      font-size: 12.5px;
      letter-spacing: 0.08em;
      padding: 6px 12px;
      cursor: pointer;
      transition: color 0.2s ease;
    }

    .dismiss-link:hover {
      color: var(--ink-secondary);
    }

    /* 飞行变形层（使用真实坐标克隆，实现丝滑两段式向上飞起 -> 收缩落位） */
    .morph-ghost {
      position: fixed;
      z-index: 100060;
      pointer-events: none;
      background:
        radial-gradient(85% 60% at 50% 24%, rgba(219, 232, 255, 0.12) 0%, transparent 72%),
        linear-gradient(175deg, #0b101b 0%, #06080f 60%, #05070c 100%);
      border: 1px solid rgba(255, 255, 255, 0.22);
      box-shadow:
        0 20px 54px rgba(0, 0, 0, 0.6),
        inset 0 1px 0 rgba(255, 255, 255, 0.2);
      display: flex;
      align-items: center;
      justify-content: center;
      overflow: hidden;
      will-change: left, top, width, height, border-radius, transform, opacity;
    }

    .morph-ghost svg {
      width: 48%;
      height: 48%;
      max-width: 112px;
      max-height: 112px;
      filter: drop-shadow(0 8px 18px rgba(0, 0, 0, 0.55));
    }

    @media (max-width: 390px) {
      .entry-16x9 {
        height: 32px;
        width: 57px;
        border-radius: 8px;
      }
      .entry-mini-label {
        font-size: 9px;
      }
      .entry-gift-mini {
        width: 19px;
        height: 19px;
      }
    }

:host {font-family:var(--font-sans); color:var(--ink-primary);line-height:normal}
button {font-family:inherit}
button:focus-visible {outline:2px solid white;outline-offset:2px}
.reward-modal{max-height:94dvh;overflow:auto}
.modal-backdrop.is-closed{visibility:hidden}
@media(prefers-reduced-motion:reduce){*{animation:none!important;transition:none!important}}
</style>`
export const dock = `<button
          id="entry-16x9"
          class="entry-16x9"
          type="button"
          aria-label="展开年度奖励入口"
        >
          <svg class="entry-star" viewBox="0 0 16 16" fill="none" aria-hidden="true">
            <path d="M8 0.5C8.3 5.2 10.8 7.7 15.5 8C10.8 8.3 8.3 10.8 8 15.5C7.7 10.8 5.2 8.3 0.5 8C5.2 7.7 7.7 5.2 8 0.5Z" fill="#FFFFFF" />
          </svg>
          <span class="entry-dot" aria-hidden="true"></span>
          <svg class="entry-gift-mini" viewBox="0 0 180 180" fill="none" aria-hidden="true">
            <defs>
              <linearGradient id="miniBody" x1="38" y1="74" x2="142" y2="150" gradientUnits="userSpaceOnUse">
                <stop offset="0%" stop-color="#8c1d1b" />
                <stop offset="100%" stop-color="#430c0e" />
              </linearGradient>
              <linearGradient id="miniLid" x1="30" y1="50" x2="150" y2="76" gradientUnits="userSpaceOnUse">
                <stop offset="0%" stop-color="#a82420" />
                <stop offset="100%" stop-color="#5e1112" />
              </linearGradient>
              <linearGradient id="miniGold" x1="84" y1="50" x2="96" y2="150" gradientUnits="userSpaceOnUse">
                <stop offset="0%" stop-color="#f7dfb0" />
                <stop offset="100%" stop-color="#b98a42" />
              </linearGradient>
            </defs>
            <rect x="38" y="76" width="104" height="74" rx="14" fill="url(#miniBody)" stroke="rgba(243,215,160,0.45)" stroke-width="4" />
            <rect x="82" y="76" width="16" height="74" fill="url(#miniGold)" />
            <rect x="30" y="50" width="120" height="28" rx="10" fill="url(#miniLid)" stroke="rgba(243,215,160,0.52)" stroke-width="4" />
            <rect x="82" y="50" width="16" height="28" fill="url(#miniGold)" />
            <path d="M90 50 C74 26, 50 30, 56 44 C60 53, 78 52, 90 50 Z" stroke="#f3d7a0" stroke-width="5" stroke-linejoin="round" />
            <path d="M90 50 C106 26, 130 30, 124 44 C120 53, 102 52, 90 50 Z" stroke="#f3d7a0" stroke-width="5" stroke-linejoin="round" />
          </svg>
          <span class="entry-mini-label">岁礼</span>
        </button>`
export const modal = `  <div id="modal-backdrop" class="modal-backdrop is-closed" role="dialog" aria-modal="true" aria-labelledby="modal-title">
    <div id="reward-modal" class="reward-modal">
      <div class="modal-stars" aria-hidden="true">
        <svg class="modal-cross-star" viewBox="0 0 24 24" fill="none">
          <path d="M12 0.8C12.5 7.8 16.2 11.5 23.2 12C16.2 12.5 12.5 16.2 12 23.2C11.5 16.2 7.8 12.5 0.8 12C7.8 11.5 11.5 7.8 12 0.8Z" fill="#FFFFFF" />
        </svg>
        <svg class="modal-cross-star sm" viewBox="0 0 24 24" fill="none">
          <path d="M12 1C12.5 8 16 11.5 23 12C16 12.5 12.5 16 12 23C11.5 16 8 12.5 1 12C8 11.5 11.5 8 12 1Z" fill="#FFFFFF" />
        </svg>
        <span class="modal-dot" style="top: 19%; left: 32%; opacity: 0.45;"></span>
        <span class="modal-dot" style="top: 34%; right: 20%; opacity: 0.35;"></span>
        <span class="modal-dot" style="top: 60%; left: 16%; opacity: 0.3;"></span>
        <span class="modal-dot" style="top: 56%; right: 14%; opacity: 0.4;"></span>
      </div>

      <button id="modal-close-btn" class="modal-close-btn" type="button" aria-label="收起至顶部入口">
        <svg width="14" height="14" viewBox="0 0 14 14" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round">
          <path d="M3 3l8 8M11 3l-8 8" />
        </svg>
      </button>

      <div class="modal-body">
        <div class="modal-kicker">ANNUAL REWARD</div>
        <h2 id="modal-title" class="modal-title">年度回响礼盒</h2>
        <p class="modal-desc">穿越这一年的对话星海，启封专属年度回响与额度礼遇。</p>

        <div class="modal-gift-stage">
          <div class="modal-gift-aura" aria-hidden="true"></div>
          <svg id="modal-gift-svg" class="modal-gift-svg" viewBox="0 0 180 180" fill="none" xmlns="http://www.w3.org/2000/svg">
            <defs>
              <linearGradient id="mLacquerBody" x1="38" y1="74" x2="142" y2="150" gradientUnits="userSpaceOnUse">
                <stop offset="0%" stop-color="#8c1d1b" />
                <stop offset="52%" stop-color="#611213" />
                <stop offset="100%" stop-color="#3a0a0c" />
              </linearGradient>
              <linearGradient id="mLacquerLid" x1="30" y1="50" x2="150" y2="76" gradientUnits="userSpaceOnUse">
                <stop offset="0%" stop-color="#a82420" />
                <stop offset="100%" stop-color="#5e1112" />
              </linearGradient>
              <linearGradient id="mGoldRibbon" x1="84" y1="50" x2="96" y2="150" gradientUnits="userSpaceOnUse">
                <stop offset="0%" stop-color="#f7dfb0" />
                <stop offset="48%" stop-color="#d4a65a" />
                <stop offset="100%" stop-color="#9e7130" />
              </linearGradient>
              <linearGradient id="mSeamGlow" x1="38" y1="74" x2="142" y2="74" gradientUnits="userSpaceOnUse">
                <stop offset="0%" stop-color="#FFFFFF" stop-opacity="0" />
                <stop offset="50%" stop-color="#FFFFFF" stop-opacity="0.72" />
                <stop offset="100%" stop-color="#FFFFFF" stop-opacity="0" />
              </linearGradient>
            </defs>

            <rect x="38" y="76" width="104" height="74" rx="10" fill="url(#mLacquerBody)" stroke="rgba(243,215,160,0.4)" stroke-width="1.3" />
            <rect x="43" y="81" width="94" height="64" rx="6" stroke="rgba(243,215,160,0.16)" stroke-width="0.9" />
            <rect x="84" y="76" width="12" height="74" fill="url(#mGoldRibbon)" />
            <g transform="translate(90 113)">
              <rect x="-11.5" y="-11.5" width="23" height="23" rx="2" transform="rotate(45)" fill="#5a1012" stroke="#f3d7a0" stroke-width="1.25" />
              <text x="0" y="4.5" text-anchor="middle" fill="#f7dfb0" font-size="11.5" font-family="Songti SC, Noto Serif SC, SimSun, serif" font-weight="600">岁</text>
            </g>

            <rect x="40" y="73.5" width="100" height="3.5" rx="2" fill="url(#mSeamGlow)" />

            <g>
              <path d="M90 50 C76 28, 52 30, 56 44 C59 53, 78 52, 90 50 Z" fill="rgba(212,166,90,0.18)" stroke="#f3d7a0" stroke-width="1.8" stroke-linejoin="round" />
              <path d="M90 50 C104 28, 128 30, 124 44 C121 53, 102 52, 90 50 Z" fill="rgba(212,166,90,0.18)" stroke="#f3d7a0" stroke-width="1.8" stroke-linejoin="round" />
              <circle cx="90" cy="50" r="4.8" fill="#f7dfb0" />
              <rect x="30" y="50" width="120" height="26" rx="7" fill="url(#mLacquerLid)" stroke="rgba(243,215,160,0.46)" stroke-width="1.3" />
              <rect x="84" y="50" width="12" height="26" fill="url(#mGoldRibbon)" />
              <path d="M38 54H142" stroke="rgba(255,234,196,0.28)" stroke-width="1" stroke-linecap="round" />
            </g>
          </svg>
        </div>
      </div>

      <div class="modal-footer">
        <button id="open-reward-btn" class="primary-btn" type="button">查看年度回响</button>
        <button id="dismiss-btn" class="dismiss-link" type="button">暂不开启，收起至顶栏</button>
      </div>
    </div>
  </div>
`
