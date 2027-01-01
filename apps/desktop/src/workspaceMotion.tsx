import { motion, useIsPresent, useReducedMotion } from "motion/react";
import type { ReactNode } from "react";

// Exiting controls must stop accepting clicks and focus before their space closes.
export function Reveal({
  children,
  className,
  horizontal = false,
  row = false,
  reorder = false,
}: {
  children: ReactNode;
  className?: string;
  horizontal?: boolean;
  row?: boolean;
  reorder?: boolean;
}) {
  const present = useIsPresent();
  const reduced = useReducedMotion();
  const Box = row ? motion.li : motion.div;
  const collapsed = horizontal ? { width: 0, opacity: 0 } : { height: 0, opacity: 0 };
  const visible = horizontal ? { width: "auto", opacity: 1 } : { height: "auto", opacity: 1 };
  return (
    <Box
      className={className}
      inert={!present}
      layout={reorder && !reduced ? "position" : false}
      initial={reduced ? false : collapsed}
      animate={{ ...visible, overflow: "clip", transitionEnd: { overflow: "visible" } }}
      exit={{ ...collapsed, overflow: "clip" }}
      transition={{ duration: reduced ? 0 : 0.16, ease: "easeOut" }}
    >
      {children}
    </Box>
  );
}

// Duplicate filenames are allowed. Keep the same key as neighboring uploads leave.
const keys = new WeakMap<object, number>();
let sequence = 0;
export function attachmentKey(file: object) {
  if (!keys.has(file)) keys.set(file, ++sequence);
  return keys.get(file);
}
