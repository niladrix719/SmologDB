// The hosted demo, built with NEXT_PUBLIC_DEMO=1: no router and no server. smologdb's query
// engine, compiled to WebAssembly (cmd/demo-wasm, built into public/demo by make demo-wasm),
// answers the router's URLs in this tab over a day of made-up logs.
export const DEMO = process.env.NEXT_PUBLIC_DEMO === "1";
// The router's address as runQuery sees it in the demo; only the path reaches the engine.
export const DEMO_ROUTER = "http://demo";

type Go = { importObject: WebAssembly.Imports; run(instance: WebAssembly.Instance): Promise<void> };
type Engine = (url: string) => { status: number; body: string };
const global = globalThis as unknown as { Go: new () => Go; smologdbFetch?: Engine };

let loading: Promise<Engine> | null = null;

function load(): Promise<Engine> {
  return (loading ??= (async () => {
    // wasm_exec.js is Go's loader, from the same Go that built engine.wasm.
    await new Promise<void>((resolve, reject) => {
      const s = Object.assign(document.createElement("script"), { src: "/demo/wasm_exec.js", onload: () => resolve() });
      s.onerror = () => reject(new Error("can't load the demo engine"));
      document.head.append(s);
    });
    const go = new global.Go();
    const bytes = await fetch("/demo/engine.wasm").then((r) => r.arrayBuffer());
    const { instance } = await WebAssembly.instantiate(bytes, go.importObject);
    void go.run(instance); // main sets smologdbFetch, then waits for the page to go away
    if (!global.smologdbFetch) throw new Error("the demo engine didn't start");
    return global.smologdbFetch;
  })());
}

// A fetch for runQuery: one of the router's URLs, answered by the engine.
export async function demoFetch(url: string): Promise<Response> {
  const { status, body } = (await load())(url);
  return new Response(body, { status, headers: { "content-type": status === 200 ? "application/json" : "text/plain" } });
}
