import { useEffect, useRef } from "react";

export type EmbedProps = {
  tenant: string;
  token: () => string | Promise<string>;
  height?: number;
  accent?: string;
  title?: string;
};
export type Deployment = { Process: string; Version: number };
type Options = EmbedProps & {
  path: string;
  instanceId?: string;
  onDeploy?: (d: Deployment) => void;
};

export function embedPath(path: string, tenant: string, instanceId?: string) {
  if (
    !["/modeler", "/inbox", "/"].includes(path) ||
    !/^[a-zA-Z0-9_-]{1,64}$/.test(tenant)
  )
    throw new Error("Invalid Orvex frame path or tenant");
  const params = new URLSearchParams({ tenant, embedded: "1" });
  if (instanceId) {
    if (!/^[0-9a-f]{32}$/.test(instanceId))
      throw new Error("Invalid Orvex instance ID");
    params.set("id", instanceId);
  }
  return path + "?" + params;
}
function Frame(props: Options) {
  const src = embedPath(props.path, props.tenant, props.instanceId);
  const ref = useRef<HTMLIFrameElement & { orvexToken?: EmbedProps["token"] }>(
    null,
  );
  const token = useRef(props.token);
  useEffect(() => {
    token.current = props.token;
  }, [props.token]);
  useEffect(() => {
    const frame = ref.current!;
    frame.orvexToken = () => token.current();
    frame.src = src;
    return () => {
      delete frame.orvexToken;
    };
  }, [src]);
  useEffect(() => {
    const onDeploy = props.onDeploy;
    if (!onDeploy) return;
    function receive(event: MessageEvent) {
      const dep = event.data?.deployment;
      if (
        event.origin === window.location.origin &&
        ref.current?.contentWindow === event.source &&
        event.data?.type === "orvex:deployed" &&
        typeof dep?.Process === "string" &&
        Number.isSafeInteger(dep.Version)
      )
        onDeploy?.(dep);
    }
    window.addEventListener("message", receive);
    return () => window.removeEventListener("message", receive);
  }, [props.onDeploy, src]);
  return (
    <iframe
      key={src}
      ref={ref}
      title={props.title}
      style={{
        height: props.height ?? 780,
        width: "100%",
        border: 0,
        display: "block",
      }}
      onLoad={(e) => {
        const doc = e.currentTarget.contentDocument;
        if (doc && props.accent && /^#[0-9a-f]{6}$/i.test(props.accent))
          doc.documentElement.style.setProperty("--blue", props.accent);
      }}
    />
  );
}
export function OrvexModeler(
  p: EmbedProps & { onDeploy?: (d: Deployment) => void },
) {
  return <Frame title="Workflow modeler" {...p} path="/modeler" />;
}
export function OrvexInbox(p: EmbedProps) {
  return <Frame title="Task inbox" {...p} path="/inbox" />;
}
export function OrvexOperations(p: EmbedProps & { instanceId?: string }) {
  return <Frame title="Operations" {...p} path="/" />;
}
