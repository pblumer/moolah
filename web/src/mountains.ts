// The value of all accounts over some months, drawn as the side of a mountain.

export interface Point {
  month: string;
  /** What people read. */
  text: string;
  /** Only for the drawing. */
  value: number;
}

const space = "http://www.w3.org/2000/svg";

function shape(name: string, attributes: Record<string, string | number>, className = ""): SVGElement {
  const element = document.createElementNS(space, name);
  for (const [key, value] of Object.entries(attributes)) element.setAttribute(key, String(value));
  if (className) element.setAttribute("class", className);
  return element;
}

// Peaks in the background: across and down, as parts of the size.
const peaks = [
  [0, 0.66],
  [0.1, 0.42],
  [0.17, 0.52],
  [0.3, 0.2],
  [0.38, 0.36],
  [0.47, 0.26],
  [0.6, 0.46],
  [0.72, 0.12],
  [0.82, 0.3],
  [1, 0.06],
] as const;

function draw(target: SVGSVGElement, points: readonly Point[]): void {
  const width = target.clientWidth;
  const height = target.clientHeight;
  if (!width || !height) return; // hidden
  const labels = points.length > 0 ? 56 : 0;
  const bottom = height - labels - 12;
  const side = Math.max(34, width * 0.05);
  const values = points.map(({ value }) => value);
  const low = Math.min(...values);
  const range = Math.max(...values) - low;
  const places = points.map(({ value }, i) => ({
    // A single month is the latest one.
    x: points.length === 1 ? width - side : side + ((width - 2 * side) * i) / (points.length - 1),
    y: bottom - (range ? (value - low) / range : 0.4) * (bottom - height * 0.3),
  }));
  const start = places[0]?.y ?? height * 0.8;
  const end = places.at(-1)?.y ?? height * 0.7;
  const line = places.map(({ x, y }) => `L${x} ${y}`).join(" ");
  target.setAttribute("viewBox", `0 0 ${width} ${height}`);
  target.replaceChildren(
    shape(
      "path",
      { d: `M${peaks.map(([x, y]) => `${x * width} ${y * height}`).join(" L")} V${height} H0Z` },
      "far",
    ),
    shape("path", { d: `M0 ${start} ${line} L${width} ${end} V${height} H0Z` }, "near"),
  );
  if (places.length > 1) target.append(shape("path", { d: line.replace("L", "M") }, "line"));
  points.forEach(({ month, text }, i) => {
    const { x = 0, y = 0 } = places[i] ?? {};
    const last = i === points.length - 1 ? " last" : "";
    target.append(shape("circle", { cx: x, cy: y, r: last ? 7 : 4.5 }, `point${last}`));
    for (const [content, down] of [
      [month, 30],
      [text, 10],
    ] as const) {
      const label = shape("text", { x, y: height - down, "text-anchor": "middle" }, `label${last}`);
      label.textContent = content;
      target.append(label);
    }
  });
}

/** Draws now and whenever the size changes. */
export function mountains(target: SVGSVGElement): (points: readonly Point[]) => void {
  let shown: readonly Point[] = [];
  new ResizeObserver(() => draw(target, shown)).observe(target);
  return (points) => {
    shown = points;
    draw(target, shown);
  };
}
