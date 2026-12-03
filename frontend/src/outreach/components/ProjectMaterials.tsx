import { useEffect, useState } from "react";
import { Icon, Modal } from "./ui";
import type { V } from "../app/domain";
import { t } from "../app/i18n";

/** A project's brief and working material (campaigns/<name>/): open one like any workspace
 *  document, or start a new one there. Other files put in the folder are listed by name. */
export function ProjectMaterials({
  project,
  busy,
  call,
  close,
  openBrief,
  open,
  create,
  error: failed = "",
}: {
  /** Why the last action failed. */
  error?: string;
  project: string;
  busy: string;
  call: <T>(action: string, args?: V) => Promise<T>;
  close: () => void;
  openBrief: () => void;
  open: (path: string) => void;
  create: (title: string) => void;
}) {
  const [materials, setMaterials] = useState<V | null>(null);
  const [error, setError] = useState("");
  const [title, setTitle] = useState("");
  useEffect(() => {
    let alive = true;
    void call<V>("project.materials", { name: project })
      .then((m) => alive && setMaterials(m))
      .catch((e) => alive && setError(String(e)));
    return () => {
      alive = false;
    };
  }, [project, call]);
  const inFolder = (path: string) => (materials ? path.slice(materials.folder.length + 1) : path);
  return (
    <Modal title={t("Project materials · {name}", { name: project })} close={busy ? undefined : close}>
      {(error || failed) && (
        <p role="alert" className="caution">
          {t(error || failed)}
        </p>
      )}
      <div className="choices materials" aria-label={t("Project materials")} role="list">
        <button role="listitem" className="choice" disabled={!!busy} onClick={openBrief}>
          <span className="choice-mark">
            <Icon name="note" size={12} />
          </span>
          <span className="grow">
            <b>{t("Project brief")}</b>
            <small>{t("What the Agent reads before working for anyone in this project.")}</small>
          </span>
        </button>
        {(materials?.documents || []).map((path: string) => (
          <button role="listitem" key={path} className="choice" disabled={!!busy} onClick={() => open(path)}>
            <span className="choice-mark">
              <Icon name="edit" size={12} />
            </span>
            <span className="grow">
              <b>{inFolder(path).replace(/\.md$/, "")}</b>
            </span>
          </button>
        ))}
        {(materials?.files || []).map((path: string) => (
          <div role="listitem" key={path} className="choice static" title={t("Kept in the project folder as it is")}>
            <span className="choice-mark">
              <Icon name="folder" size={12} />
            </span>
            <span className="grow faint">{inFolder(path)}</span>
          </div>
        ))}
      </div>
      <form
        className="row-gap materials-new"
        onSubmit={(e) => {
          e.preventDefault();
          if (title.trim()) create(title);
        }}
      >
        <input aria-label={t("New document name")} placeholder={t("New document name")} value={title} disabled={!!busy} onChange={(e) => setTitle(e.target.value)} />
        <button className="btn" disabled={!!busy || !title.trim()}>
          <Icon name="plus" />
          {t("New document")}
        </button>
      </form>
      {materials && <p className="faint small">{t("Documents live in {folder}/ in the workspace. Files you put there yourself, such as PDFs, are listed and left as they are.", { folder: materials.folder })}</p>}
    </Modal>
  );
}
