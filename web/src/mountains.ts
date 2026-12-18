// The value of all accounts over some months. The theme says how to draw it: as
// the side of a mountain, as steps or as an area.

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

/** Colored columns, as the background before signing in. */
function fields(width: number, height: number): SVGElement[] {
  return [0.35, 0.6, 0.45, 0.8, 0.55, 0.95].map((share, i) => {
    const part = width / 6;
    const size = { x: i * part, y: height * (1 - share), width: part + 1, height: height * share };
    const field = shape("rect", size, "field");
    field.dataset["color"] = String(i);
    return field;
  });
}

const redraws: (() => void)[] = [];

/** Draws everything again, for another theme. */
export function redraw(): void {
  for (const action of redraws) action();
}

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
  target.setAttribute("viewBox", `0 0 ${width} ${height}`);
  const style = getComputedStyle(target).getPropertyValue("--chart").trim();
  if (points.length === 0 && style !== "mountain") {
    target.replaceChildren(...(style === "area" ? fields(width, height) : []));
    return;
  }
  const label = (content: string, x: number, y: number, last: boolean, anchor = "middle") => {
    const element = shape("text", { x, y, "text-anchor": anchor }, last ? "label last" : "label");
    element.textContent = content;
    return element;
  };
  if (style === "steps") {
    const step = width / points.length;
    const base = height - 28;
    const tops = values.map((value) => base - (0.2 + 0.6 * (range ? (value - low) / range : 0.5)) * base);
    const path = tops.map((y, i) => `${i ? "L" : "M"}${i * step} ${y} H${(i + 1) * step}`).join(" ");
    target.replaceChildren(
      shape("path", { d: `${path} V${base} H0Z` }, "near"),
      shape("path", { d: path }, "line"),
      ...points.flatMap(({ month, text }, i) => {
        const last = i === points.length - 1;
        const middle = (i + 0.5) * step;
        return [label(text, middle, (tops[i] ?? 0) - 10, last), label(month, middle, height - 9, last)];
      }),
    );
    return;
  }
  const places = points.map(({ value }, i) => ({
    // A single month is the latest one.
    x: points.length === 1 ? width - side : side + ((width - 2 * side) * i) / (points.length - 1),
    y: bottom - (range ? (value - low) / range : 0.4) * (bottom - height * 0.3),
  }));
  const start = places[0]?.y ?? height * 0.8;
  const end = places.at(-1)?.y ?? height * 0.7;
  const line = places.map(({ x, y }) => `L${x} ${y}`).join(" ");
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
    const last = i === points.length - 1;
    target.append(
      shape("circle", { cx: x, cy: y, r: last ? 7 : 4.5 }, last ? "point last" : "point"),
      label(month, x, height - 30, last),
      label(text, x, height - 10, last),
    );
  });
}

/** Draws now and whenever the size changes. */
export function mountains(target: SVGSVGElement): (points: readonly Point[]) => void {
  let shown: readonly Point[] = [];
  redraws.push(() => draw(target, shown));
  new ResizeObserver(() => draw(target, shown)).observe(target);
  return (points) => {
    shown = points;
    draw(target, shown);
  };
}
