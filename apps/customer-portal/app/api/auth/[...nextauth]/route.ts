// Auth.js v5 catch-all route handler — re-exports the GET/POST handlers from lib/auth.ts.
import { handlers } from "@/lib/auth";

export const { GET, POST } = handlers;
