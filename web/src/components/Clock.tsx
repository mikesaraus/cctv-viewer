// The live local date and 12 h time, for the grid header and full screen:
// "2026-12-21  1:29:47 PM". Ticks every second.
import { useEffect, useState } from 'preact/hooks';

const two = (v: number) => String(v).padStart(2, '0');

/** Local date as YYYY-MM-DD. */
export function formatDate(d: Date): string {
  return `${d.getFullYear()}-${two(d.getMonth() + 1)}-${two(d.getDate())}`;
}

/** Local time, 12 h: h:MM:SS AM/PM (midnight 12:00:00 AM, noon 12:00:00 PM). */
export function formatClock(d: Date): string {
  const h = d.getHours();
  return `${h % 12 || 12}:${two(d.getMinutes())}:${two(d.getSeconds())} ${h < 12 ? 'AM' : 'PM'}`;
}

export function Clock() {
  const [t, setT] = useState(() => new Date());
  useEffect(() => {
    const id = setInterval(() => setT(new Date()), 1000);
    return () => clearInterval(id);
  }, []);
  const date = formatDate(t);
  return (
    <time class="clock" dateTime={`${date}T${two(t.getHours())}:${two(t.getMinutes())}:${two(t.getSeconds())}`}>
      <span class="clock-date">{date}</span> <span class="clock-time">{formatClock(t)}</span>
    </time>
  );
}
