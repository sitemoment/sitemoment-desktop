import { relative, type V } from "../app/domain";
import { locale, t } from "../app/i18n";

/** A date from a data source, as a date: facts can lie in the future (a renewal), so not relative. */
export function sourceDate(value: unknown) {
  const at = Date.parse(String(value ?? ""));
  return Number.isNaN(at) ? String(value ?? "") : new Date(at).toLocaleDateString(locale);
}

/** The attributes a data source reports for one person (GCSP `facts`). */
export function FactList({ facts }: { facts: V[] }) {
  if (!facts.length) return <p className="faint">{t("The source provided no attributes.")}</p>;
  return (
    <dl className="facts">
      {facts.map((x) => (
        <div key={x.key}>
          <dt>
            {x.label}
            {x.pii && <span className="faint"> · {t("Personal data")}</span>}
          </dt>
          <dd>{x.type === "datetime" ? sourceDate(x.value) : String(x.value)}</dd>
        </div>
      ))}
    </dl>
  );
}

/** One linked source identity of a contact (`source.person`): its facts and how they changed. */
export function SourceFactsCard({ fact: f }: { fact: V }) {
  const history = ((f.history || []) as V[]).filter((h) => h.key);
  return (
    <section className="card">
      <h3>
        {t("Source facts")} <span className="k fact">{f.source_name || f.source}</span>
      </h3>
      <FactList facts={f.facts || []} />
      {history.length > 0 && (
        <details className="fact-history">
          <summary>{t("Changes {n}", { n: history.length })}</summary>
          <ul>
            {history
              .slice(-8)
              .reverse()
              .map((h, i) => (
                <li key={i}>
                  <span className="faint">{sourceDate(h.at)}</span> {h.label || h.key}
                  {t(": ")}
                  {h.from} → <b>{h.to}</b>
                </li>
              ))}
          </ul>
        </details>
      )}
      {f.synced_at && (
        <p className="faint small">
          {f.external_id} · {t("synced {when}", { when: relative(f.synced_at) })}
        </p>
      )}
    </section>
  );
}
