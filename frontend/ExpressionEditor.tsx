import { useEffect, useRef, useState, type ReactNode } from "react";
import { Compartment, EditorState } from "@codemirror/state";
import {
  EditorView,
  keymap,
  placeholder as hint,
  type Command,
} from "@codemirror/view";
import {
  autocompletion,
  closeBrackets,
  closeBracketsKeymap,
  startCompletion,
  type Completion,
  type CompletionContext,
  type CompletionResult,
} from "@codemirror/autocomplete";
import { forceLinting, linter, type Diagnostic } from "@codemirror/lint";
import { defaultKeymap, history, historyKeymap } from "@codemirror/commands";
import {
  HighlightStyle,
  StreamLanguage,
  syntaxHighlighting,
} from "@codemirror/language";
import { tags } from "@lezer/highlight";
import {
  compileProblem,
  diagnose,
  entries,
  format,
  members,
  operators,
  sampleFor,
  typesFor,
  type Entry,
  type Language,
  type Mode,
  type Row,
  type Scope,
} from "./expression";

export type Evaluation = { Stage?: string; Error?: string; Result?: boolean };
export type Evaluate = (request: {
  Language: Language;
  Source: string;
  Types: Record<string, string>;
  Variables: Record<string, unknown>;
}) => Promise<Evaluation>;
type Props = {
  value: string;
  onChange: (value: string) => void;
  mode: Mode;
  scope: Scope;
  label: string;
  language?: Language;
  onLanguage?: (l: Language) => void;
  evaluate?: Evaluate;
  disabled?: boolean;
  note?: ReactNode;
  placeholder?: string;
};
type Option = Completion & { source?: string; status?: string };

// One tokenizer serves the CEL and FEEL subsets Orvex compiles.
const expressionLanguage = StreamLanguage.define<{ member: boolean }>({
  startState: () => ({ member: false }),
  token(stream, state) {
    if (stream.eatSpace()) return null;
    if (
      stream.match(/^"(?:[^"\\]|\\.)*"?/) ||
      stream.match(/^'(?:[^'\\]|\\.)*'?/)
    )
      return "string";
    if (stream.match(/^\d+/)) return "number";
    if (stream.match(/^(?:true|false|null)\b/)) return "atom";
    if (stream.match(/^(?:in|and|or|not)\b/)) return "keyword";
    if (stream.match(/^[A-Za-z_]\w*/)) {
      const member = state.member;
      state.member = false;
      return member ? "propertyName" : "variableName";
    }
    if (stream.eat(".")) {
      state.member = true;
      return "punctuation";
    }
    if (stream.match(/^(?:==|!=|>=|<=|&&|\|\||[<>=!+\-*/%?:])/))
      return "operator";
    stream.next();
    return null;
  },
});
const highlight = HighlightStyle.define([
  { tag: tags.variableName, color: "#0f62fe" },
  { tag: tags.propertyName, color: "#6929c4" },
  { tag: tags.number, color: "#198038" },
  { tag: tags.string, color: "#a2191f" },
  { tag: [tags.atom, tags.keyword], color: "#9f1853", fontWeight: "600" },
  { tag: tags.operator, color: "#525252" },
]);
const statusNote: Record<string, string> = {
  partial: "⚠ some paths",
  later: "✕ not run yet",
  elsewhere: "✕ other branch",
  sample: "Process Input",
};
const single = (m: Mode) => m !== "condition";

export function OrvexExpressionEditor(props: Props) {
  const host = useRef<HTMLDivElement>(null);
  const view = useRef<EditorView>(null);
  const latest = useRef(props);
  latest.current = props;
  const editable = useRef(new Compartment());
  const [result, setResult] = useState<{ e: Evaluation; rows: Row[] }>();
  const [busy, setBusy] = useState(false);

  function complete(ctx: CompletionContext): CompletionResult | null {
    const p = latest.current;
    if (p.disabled) return null;
    const before = ctx.state.sliceDoc(0, ctx.pos);
    if (p.mode === "result") {
      const word = ctx.matchBefore(/\w*$/)!;
      if (!word.text && !ctx.explicit && !/^\s*$/.test(before)) return null;
      return {
        from: word.from,
        validFor: /^\w*$/,
        options: (p.scope.fields || []).map(([k, t]) => ({
          label: k,
          detail: t,
          source: "Result",
          type: "property",
        })),
      };
    }
    if (p.mode === "assignee" && !before.trimStart().startsWith("="))
      return null;
    if ((before.match(/["']/g)?.length || 0) % 2) return null;
    const all = entries(p.scope);
    const word = ctx.matchBefore(/[A-Za-z_][\w.]*$/);
    if (word) {
      const dot = word.text.lastIndexOf(".");
      const parent = dot < 0 ? "" : word.text.slice(0, dot);
      if (parent && !all.has(parent) && !members(all, parent).length)
        return null;
      return {
        from: word.from + dot + 1,
        validFor: /^\w*$/,
        options: options(all, parent, p.mode),
      };
    }
    if (p.mode === "condition") {
      const m = /([A-Za-z_][\w.]*)\s+$/.exec(before);
      const e = m && all.get(m[1]);
      if (e)
        return {
          from: ctx.pos,
          options: operators(e.type, p.language || "cel").map((o, i) => ({
            label: o.label,
            detail: o.detail,
            type: "keyword",
            boost: -i,
            apply: (v, _c, from, to) => {
              const insert = o.insert || o.label + " ";
              // Method calls attach to the path, so drop the typed space.
              const start = o.insert?.startsWith(".")
                ? from - (before.length - before.trimEnd().length)
                : from;
              const quote = insert.indexOf('""');
              v.dispatch({
                changes: { from: start, to, insert },
                selection: {
                  anchor: start + (quote >= 0 ? quote + 1 : insert.length),
                },
              });
            },
          })),
        };
    }
    if (ctx.explicit || /^\s*=\s*$/.test(before))
      return { from: ctx.pos, options: options(all, "", p.mode) };
    return null;
  }

  function options(all: Map<string, Entry>, parent: string, mode: Mode) {
    const rank: Record<string, number> = {
      available: 4,
      sample: 3,
      partial: 2,
    };
    return members(all, parent).map((e): Option => ({
      label: e.path.slice(parent ? parent.length + 1 : 0),
      detail: e.type,
      source:
        mode === "target"
          ? e.source
          : statusNote[e.status] && e.status !== "sample"
            ? (e.source ? e.source + " · " : "") + statusNote[e.status]
            : e.source,
      status: mode === "target" ? "available" : e.status,
      type: parent ? "property" : "variable",
      boost: mode === "target" ? 0 : (rank[e.status] ?? -2),
      apply: (v, _c, from, to) => {
        const label = e.path.slice(parent ? parent.length + 1 : 0);
        const deeper = members(all, e.path).length > 0;
        const insert = label + (deeper ? "." : mode === "condition" ? " " : "");
        v.dispatch({
          changes: { from, to, insert },
          selection: { anchor: from + insert.length },
        });
        if (deeper || mode === "condition")
          setTimeout(() => startCompletion(v));
      },
    }));
  }

  async function lint(v: EditorView): Promise<Diagnostic[]> {
    const p = latest.current;
    const src = v.state.doc.toString();
    if (p.disabled) {
      setResult(undefined);
      return [];
    }
    const all = entries(p.scope);
    const found: Diagnostic[] = diagnose(src, p.mode, all, p.scope.fields);
    if (p.mode !== "condition" || !p.evaluate) return found;
    if (!src.trim()) {
      setResult(undefined);
      return found;
    }
    const { vars, rows } = sampleFor(p.scope, src);
    setBusy(true);
    try {
      const e = await p.evaluate({
        Language: p.language || "cel",
        Source: src,
        Types: typesFor(all),
        Variables: vars,
      });
      if (v.state.doc.toString() !== src) return found;
      setResult({ e, rows });
      if (
        e.Stage === "compile" &&
        e.Error &&
        !found.some((d) => d.severity === "error")
      )
        found.push(compileProblem(src, e.Error));
    } catch (err) {
      setResult({ e: { Stage: "request", Error: String(err) }, rows });
    } finally {
      setBusy(false);
    }
    return found;
  }

  useEffect(() => {
    const p = latest.current;
    const blockEnter: Command = () => single(latest.current.mode);
    const v = new EditorView({
      parent: host.current!,
      state: EditorState.create({
        doc: p.value,
        extensions: [
          history(),
          closeBrackets(),
          expressionLanguage,
          syntaxHighlighting(highlight),
          autocompletion({
            override: [complete],
            icons: false,
            activateOnTypingDelay: 60,
            optionClass: (c: Option) =>
              c.status === "later" || c.status === "elsewhere"
                ? "cm-orvexOff"
                : c.status === "partial"
                  ? "cm-orvexPartial"
                  : "",
            addToOptions: [
              {
                render: (c: Option) => {
                  const s = document.createElement("span");
                  s.className = "cm-orvexSource";
                  s.textContent = c.source || "";
                  return s;
                },
                position: 90,
              },
            ],
          }),
          linter(lint, { delay: 300 }),
          keymap.of([
            ...closeBracketsKeymap,
            { key: "Enter", run: blockEnter },
            ...defaultKeymap,
            ...historyKeymap,
          ]),
          EditorState.transactionFilter.of((tr) =>
            single(latest.current.mode) && tr.newDoc.lines > 1 ? [] : tr,
          ),
          editable.current.of([
            EditorView.editable.of(!p.disabled),
            EditorState.readOnly.of(!!p.disabled),
          ]),
          EditorView.contentAttributes.of({
            "aria-label": p.label,
            spellcheck: "false",
          }),
          p.placeholder ? hint(p.placeholder) : [],
          EditorView.lineWrapping,
          EditorView.updateListener.of((u) => {
            if (!u.docChanged) return;
            const value = u.state.doc.toString();
            latest.current.onChange(value);
            // Properties are applied explicitly; flag unapplied edits.
            u.view.dom
              .closest(".properties")
              ?.setAttribute("data-pending", "true");
          }),
        ],
      }),
    });
    view.current = v;
    return () => {
      v.destroy();
      view.current = null;
    };
  }, []);

  useEffect(() => {
    const v = view.current;
    if (v && v.state.doc.toString() !== props.value)
      v.dispatch({
        changes: { from: 0, to: v.state.doc.length, insert: props.value },
      });
  }, [props.value]);

  useEffect(() => {
    const v = view.current;
    if (!v) return;
    v.dispatch({
      effects: editable.current.reconfigure([
        EditorView.editable.of(!props.disabled),
        EditorState.readOnly.of(!!props.disabled),
      ]),
    });
    forceLinting(v);
  }, [props.disabled, props.scope, props.language]);

  const e = result?.e;
  const verdict =
    e?.Result === true ? "TRUE" : e?.Result === false ? "FALSE" : undefined;
  return (
    <div
      className={
        "orvexExpr " + props.mode + (props.disabled ? " disabled" : "")
      }
    >
      {props.mode === "condition" && (
        <div className="exprHead">
          <span>{props.label}</span>
          {props.onLanguage && (
            <select
              aria-label="Expression language"
              value={props.language}
              disabled={props.disabled}
              onChange={(x) => props.onLanguage!(x.target.value as Language)}
            >
              <option value="cel">CEL</option>
              <option value="feel">FEEL</option>
            </select>
          )}
        </div>
      )}
      <div className="exprHost" ref={host} />
      {props.note}
      {props.mode === "condition" && props.evaluate && e && !props.disabled && (
        <div
          className={
            "exprResult " +
            (verdict === "TRUE" ? "yes" : verdict === "FALSE" ? "no" : "bad")
          }
          aria-live="polite"
        >
          <strong>
            {busy
              ? "Evaluating…"
              : verdict
                ? (verdict === "TRUE" ? "✓ " : "✕ ") + verdict
                : e.Stage === "compile"
                  ? "Cannot compile"
                  : "Cannot evaluate"}
          </strong>
          {!verdict && e.Stage !== "compile" && <small>{e.Error}</small>}
          {result!.rows.length > 0 && (
            <table>
              <tbody>
                {result!.rows.map((r) => (
                  <tr key={r.path}>
                    <td>{r.path}</td>
                    <td>{r.type}</td>
                    <td>{format(r.value)}</td>
                    <td>{r.source}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          )}
        </div>
      )}
    </div>
  );
}
