import { Children, type CSSProperties } from "react";
import type { Components } from "react-markdown";
import { orderedListMarkerDigits } from "./markdown-list-marker";

// #53666: shared `ol` renderer for every prose surface (main Markdown, question-body previews, decision cards,
// extension Markdown). It exposes the exact rendered marker width as `data-marker-digits` and `--marker-digits`, so
// styles.css can size the inline-start indent for arbitrary digit counts, including `start` crossings.
export const ProseOl: NonNullable<Components["ol"]> = ({ children, start, node: _node, style, ...rest }) => {
  const digits = orderedListMarkerDigits(start, Children.count(children));
  return (
    <ol
      {...rest}
      start={start}
      data-marker-digits={String(digits)}
      style={{ ...(style as CSSProperties | undefined), "--marker-digits": digits } as CSSProperties}
    >
      {children}
    </ol>
  );
};
