import { APIError } from "@/api";

type Finding = { kind: string; line?: number };

// secretsFound describes the secrets for which the server refused an
// upload, or is undefined for any other error.
export function secretsFound(e: unknown): string | undefined {
  if (!(e instanceof APIError) || e.code !== "secrets_detected") return undefined;
  const { findings = [] } = (e.details ?? {}) as { findings?: Finding[] };
  const found = findings
    .map((f) => (f.line ? `${f.kind} on line ${f.line}` : f.kind))
    .join(", ");
  return `This file has secrets: ${found}. Remove them, or upload anyway if they must stay.`;
}
