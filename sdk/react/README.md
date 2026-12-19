# Orvex React

Use a same-origin reverse proxy for the Orvex pages, assets and tenant APIs. Build with Node 24 from the repository root using `npm ci && npm pack ./sdk/react`. Install the resulting tarball in a React 18+ host. The authenticated principal controls permissions. Never trust a user name passed by a component.

```tsx
import { OrvexInbox, OrvexModeler, OrvexOperations } from "@orvex/react";

const options = { tenant: "acme", token: getAccessToken, accent: "#006b56" };
<OrvexInbox {...options} />;
<OrvexModeler {...options} onDeploy={console.log} />;
<OrvexOperations {...options} instanceId={id} />;
```

The token callback runs per request. Serve only trusted pages on this origin. Tokens stay off the URL. A tenant change remounts the frame. Remount it on identity changes as well. The options include a six-digit accent color, title and height. The BPMN.io watermark stays visible. See the purchase request demo at `/erp?tenant=acme` on a disposable server. Creating a request deploys a real definition and starts an instance.
