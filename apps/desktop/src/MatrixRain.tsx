import { useEffect, useRef } from "react";
import { useReducedMotion } from "motion/react";

// Adapted from openflare.cloud/src/components/matrix-rain.tsx.
const glyphs =
  "アイウエオカキクケコサシスセソタチツテトナニヌネノハヒフヘホマミムメモヤユヨラリルレロワヲン01";
const cell = 16;

export function MatrixRain() {
  const canvasRef = useRef<HTMLCanvasElement>(null);
  const reducedMotion = useReducedMotion();

  useEffect(() => {
    const canvas = canvasRef.current;
    const ctx = canvas?.getContext("2d");
    if (!canvas || !ctx) return;

    const drops: { row: number; speed: number; trail: string[] }[] = [];
    let timer: number | undefined;
    const glyph = () => glyphs[Math.floor(Math.random() * glyphs.length)];

    let height = 0;
    let trail = "",
      head = "";
    const draw = (advance = false) => {
      ctx.clearRect(0, 0, canvas.width, canvas.height);
      drops.forEach((drop, column) => {
        const previous = Math.floor(drop.row);
        if (advance) drop.row += drop.speed;
        if (drop.row > height / cell + drop.trail.length) {
          drop.row = -Math.random() * 12;
        }
        const row = Math.floor(drop.row);
        if (row !== previous) {
          drop.trail.pop();
          drop.trail.unshift(glyph());
        }
        drop.trail.forEach((char, index) => {
          const y = (row - index) * cell;
          if (y < 0 || y > height + cell) return;
          ctx.fillStyle = index === 0 ? head : trail;
          ctx.globalAlpha = (1 - index / drop.trail.length) ** 2;
          ctx.fillText(char, column * cell * 2, y);
        });
      });
    };

    const palette = () => {
      const style = getComputedStyle(canvas);
      trail = style.color;
      head = `color-mix(in oklch, ${trail}, ${style.getPropertyValue("--foreground")} 60%)`;
      draw();
    };

    const resize = () => {
      const width = canvas.clientWidth;
      height = canvas.clientHeight;
      const scale = Math.min(window.devicePixelRatio, 2);
      canvas.width = Math.round(width * scale);
      canvas.height = Math.round(height * scale);
      ctx.setTransform(scale, 0, 0, scale, 0, 0);
      ctx.font = "14px monospace";
      // Keep existing streams in place while the sidebar moves.
      const count = Math.ceil(width / (cell * 2));
      drops.length = Math.min(count, drops.length);
      while (drops.length < count) {
        drops.push({
          row: Math.random() * (height / cell + 16),
          speed: 0.35 + Math.random() * 0.65,
          trail: Array.from({ length: 12 + Math.floor(Math.random() * 16) }, glyph),
        });
      }
      palette();
    };

    const syncPlayback = () => {
      window.clearInterval(timer);
      if (!reducedMotion && !document.hidden) timer = window.setInterval(() => draw(true), 75);
    };

    const size = new ResizeObserver(resize);
    size.observe(canvas);
    const theme = new MutationObserver(palette);
    theme.observe(document.documentElement, { attributes: true, attributeFilter: ["data-theme"] });
    syncPlayback();

    document.addEventListener("visibilitychange", syncPlayback);
    return () => {
      window.clearInterval(timer);
      size.disconnect();
      theme.disconnect();
      document.removeEventListener("visibilitychange", syncPlayback);
    };
  }, [reducedMotion]);

  return (
    <canvas
      aria-hidden="true"
      ref={canvasRef}
      data-review-rain
      className="pointer-events-none absolute inset-0 h-full w-full opacity-35 text-accent"
      style={{ maskImage: "radial-gradient(ellipse at center, transparent 18%, black 64%)" }}
    />
  );
}
