import { useQuery } from "@tanstack/react-query";
import { streamsQuery } from "../api/queries";
import { inputClass } from "./Page";

/**
 * A stream filter: a select filled from /api/v1/streams. When the stream list is unavailable, a
 * text field (exact match) is offered instead, so filtering never depends on invented options.
 */
export function StreamFilter({ value, id = "filter-stream" }: { value: string | undefined; id?: string }) {
  const streams = useQuery(streamsQuery());
  const names = streams.isError ? undefined : streams.data?.streams.map((s) => s.stream);
  return (
    <div className="flex flex-col gap-1">
      <label htmlFor={id} className="text-xs font-semibold">
        Stream
      </label>
      {names ? (
        <select id={id} name="stream" defaultValue={value ?? ""} className={`${inputClass} max-w-md`}>
          <option value="">All streams</option>
          {value && !names.includes(value) ? <option value={value}>{value}</option> : null}
          {names.map((n) => (
            <option key={n} value={n}>
              {n}
            </option>
          ))}
        </select>
      ) : (
        <input
          id={id}
          name="stream"
          type="text"
          defaultValue={value ?? ""}
          maxLength={512}
          className={`${inputClass} w-80 font-mono`}
        />
      )}
    </div>
  );
}

/** Reads a form field as a string; "" when absent. */
export function field(form: HTMLFormElement, name: string): string {
  const v = new FormData(form).get(name);
  return typeof v === "string" ? v.trim() : "";
}
