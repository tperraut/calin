import { createSignal, createUniqueId, Show } from "solid-js";
import type { Budget } from "../gen/Budget";
import { budgetFromFields } from "../lib/budget";
import { createRequest } from "../lib/request";
import { onFormSubmit } from "../lib/submit";
import { ErrorNote } from "./ErrorNote";

/**
 * A budget's two caps, tokens and dollars, either or both; empty is no cap.
 * Save sends it; "No budget" sends one that caps nothing.
 */
export function BudgetEditor(props: {
  value: Budget | null | undefined;
  onSave: (budget: Budget) => Promise<void> | void;
  saveLabel?: string;
  /** Offers "No budget" beside Save. */
  clearable?: boolean;
}) {
  const [tokens, setTokens] = createSignal(() => capField(props.value?.tokens));
  const [cost, setCost] = createSignal(() => capField(props.value?.cost_usd));
  const [invalid, setInvalid] = createSignal(false);
  const save = createRequest(async (budget: Budget) => {
    await props.onSave(budget);
  });

  async function submit(): Promise<void> {
    const budget = budgetFromFields(tokens(), cost());
    setInvalid(budget === undefined);
    if (budget) await save.run(budget);
  }

  return (
    <form class="flex flex-col gap-2" novalidate onSubmit={onFormSubmit(submit)}>
      <BudgetFields tokens={tokens()} cost={cost()} onTokens={setTokens} onCost={setCost} />
      <Show when={invalid()}>
        <p role="alert" class="text-sm text-tone-danger">
          Each cap is a number, 0 or more, or empty for none.
        </p>
      </Show>
      <ErrorNote message={save.error()} />
      <div class="flex items-center justify-end gap-2">
        <Show when={props.clearable === true}>
          <button
            type="button"
            class="btn btn-ghost"
            disabled={save.busy()}
            onClick={() => void save.run({ tokens: null, cost_usd: null })}
          >
            No budget
          </button>
        </Show>
        <button type="submit" class="btn" disabled={save.busy()}>
          {save.busy() ? "Saving…" : (props.saveLabel ?? "Save")}
        </button>
      </div>
    </form>
  );
}

/** The two caps as fields, for a form of its own or a larger one. */
export function BudgetFields(props: {
  tokens: string;
  cost: string;
  onTokens: (value: string) => void;
  onCost: (value: string) => void;
}) {
  const tokensId = createUniqueId();
  const costId = createUniqueId();
  return (
    <div class="flex flex-wrap gap-2">
      <div class="flex min-w-0 flex-1 basis-32 flex-col gap-1">
        <label for={tokensId} class="text-sm font-medium">
          Tokens
        </label>
        <input
          id={tokensId}
          class="field h-11 px-3 font-mono"
          inputmode="numeric"
          placeholder="No cap"
          autocomplete="off"
          value={props.tokens}
          onInput={(event) => props.onTokens(event.currentTarget.value)}
        />
      </div>
      <div class="flex min-w-0 flex-1 basis-32 flex-col gap-1">
        <label for={costId} class="text-sm font-medium">
          Cost ($)
        </label>
        <input
          id={costId}
          class="field h-11 px-3 font-mono"
          inputmode="decimal"
          placeholder="No cap"
          autocomplete="off"
          value={props.cost}
          onInput={(event) => props.onCost(event.currentTarget.value)}
        />
      </div>
    </div>
  );
}

/** A cap as a field holds it: empty for none. */
export const capField = (value: number | null | undefined): string =>
  value === null || value === undefined ? "" : String(value);
