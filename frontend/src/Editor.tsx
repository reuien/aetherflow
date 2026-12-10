import { useEffect, useRef, useState } from 'react'
import {
  ReactFlow,
  Background,
  Controls,
  addEdge,
  useNodesState,
  useEdgesState,
  type Connection,
  type ReactFlowInstance,
} from '@xyflow/react'
import {
  Plus,
  Save,
  Play,
  CheckCheck,
  Code2,
  Globe,
  Sparkles,
  Trash2,
  ArrowLeft,
  LayoutGrid,
} from 'lucide-react'
import { api, errorMessage } from './api'
import { ErrorBanner, Field, JsonField, Modal } from './components'
import {
  arrange,
  readDefinition,
  readPositions,
  rememberRun,
  savePositions,
  serialize,
  starter,
  wouldCycle,
  type CanvasNode,
} from './graph'
import { FlowNode } from './FlowNode'
import { setPendingChanges } from './navigation'
import type { Draft, Validation, WorkflowNode } from './types'
const nodeTypes = { workflow: FlowNode }
export function Editor({
  draft,
  navigate,
}: {
  draft?: Draft
  navigate: (path: string) => void
}) {
  const initial = useRef(
    arrange(draft?.definition || starter, readPositions(draft?.id)),
  )
  const [nodes, setNodes, onNodesChange] = useNodesState(initial.current.nodes)
  const [edges, setEdges, onEdgesChange] = useEdgesState(initial.current.edges)
  const [base, setBase] = useState(draft?.definition || starter)
  const [record, setRecord] = useState(draft)
  const [name, setName] = useState(draft?.name || '未命名工作流')
  const [description, setDescription] = useState(draft?.description || '')
  const [selected, setSelected] = useState<string>()
  const [dirty, setDirty] = useState(!draft)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const [validation, setValidation] = useState<Validation>()
  const [modal, setModal] = useState<'json' | 'run'>()
  const [raw, setRaw] = useState('')
  const [input, setInput] = useState('{}')
  const [flow, setFlow] = useState<ReactFlowInstance<CanvasNode>>()
  const createKey = useRef(crypto.randomUUID())
  const submission = useRef<{ body: string; key: string } | null>(null)
  const [invalidFields, setInvalidFields] = useState<Record<string, boolean>>(
    {},
  )
  const [jsonDrafts, setJsonDrafts] = useState<Record<string, string>>({})
  const preparedRun = useRef<Draft['definition'] | null>(null)
  useEffect(() => {
    const live = new Set(nodes.map((n) => n.id))
    const keep = ([key]: [string, unknown]) => live.has(key.split(':')[0])
    setInvalidFields((all) =>
      Object.fromEntries(Object.entries(all).filter(keep)),
    )
    setJsonDrafts((all) => Object.fromEntries(Object.entries(all).filter(keep)))
  }, [nodes.length])
  const [jsonRevision, setJsonRevision] = useState(0)
  useEffect(() => {
    setPendingChanges(dirty)
    const prevent = (event: BeforeUnloadEvent) => {
      if (dirty) event.preventDefault()
    }
    window.addEventListener('beforeunload', prevent)
    return () => {
      setPendingChanges(false)
      window.removeEventListener('beforeunload', prevent)
    }
  }, [dirty])
  useEffect(() => {
    const timer = setTimeout(
      () => void flow?.fitView({ padding: 0.2, maxZoom: 1 }),
      120,
    )
    return () => clearTimeout(timer)
  }, [flow, jsonRevision])
  const form = useRef<HTMLFormElement>(null)
  const node = nodes.find((n) => n.id === selected)
  const touch = () => {
    setDirty(true)
    setValidation(undefined)
    preparedRun.current = null
  }
  const back = () => navigate('/workflows')
  function add(type: string, position?: { x: number; y: number }) {
    let index = 1
    while (nodes.some((n) => n.id === `${type}_${index}`)) index++
    const id = `${type}_${index}`
    const nodePosition = position || { x: 64, y: 88 + nodes.length * 156 }
    const definition: WorkflowNode =
      type === 'http'
        ? { id, type, method: 'GET', url: '', timeout: '30s' }
        : { id, type, prompt: '', timeout: '60s' }
    setNodes((n) => [
      ...n,
      { id, type: 'workflow', position: nodePosition, data: { definition } },
    ])
    setSelected(id)
    touch()
    if (!position && flow) {
      void flow.setCenter(nodePosition.x + 111, nodePosition.y + 55, {
        zoom: flow.getZoom(),
        duration: 200,
      })
    }
  }
  function patch(change: Partial<WorkflowNode>) {
    setNodes((all) =>
      all.map((n) =>
        n.id === selected
          ? {
              ...n,
              data: {
                ...n.data,
                definition: { ...n.data.definition, ...change },
              },
            }
          : n,
      ),
    )
    touch()
  }
  function connect(connection: Connection) {
    if (wouldCycle(connection.source, connection.target, edges)) {
      setError('这条连线会形成环，请调整依赖方向。')
      return
    }
    setEdges((all) => addEdge({ ...connection, type: 'smoothstep' }, all))
    setError('')
    touch()
  }
  async function save(copy = false): Promise<Draft | undefined> {
    if (Object.values(invalidFields).some(Boolean))
      throw new Error('请修正节点配置中的 JSON 格式错误后保存。')
    if (!name.trim()) throw new Error('请填写草稿名称。')
    if (!form.current?.reportValidity()) return
    const definition = serialize(base, nodes, edges)
    const body = { name, description, definition }
    const saved =
      record && !copy
        ? await api.update(record.id, body, record.version)
        : await api.create(body, createKey.current)
    setRecord(saved)
    savePositions(saved.id, nodes)
    setDirty(false)
    createKey.current = crypto.randomUUID()
    return saved
  }
  async function act(action: 'save' | 'validate' | 'run' | 'copy') {
    if (busy) return
    setBusy(true)
    setError('')
    try {
      const saved = await save(action === 'copy')
      if (!saved) return
      if (
        (!record || action === 'copy') &&
        (action === 'save' || action === 'copy')
      ) {
        setPendingChanges(false)
        navigate(`/workflows/${encodeURIComponent(saved.id)}`)
        return
      }
      if (action === 'validate' || action === 'run') {
        const result = await api.validate(saved.id)
        setValidation(result)
        if (action === 'run' && result.valid) {
          preparedRun.current = saved.definition
          setModal('run')
        }
      }
    } catch (e) {
      setError(errorMessage(e))
    } finally {
      setBusy(false)
    }
  }
  async function execute() {
    setBusy(true)
    setError('')
    try {
      const parsed: unknown = JSON.parse(input)
      if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed))
        throw new Error('执行输入必须是 JSON 对象。')
      const definition = preparedRun.current
      if (!definition) throw new Error('工作流已修改，请重新校验后执行。')
      const body = JSON.stringify({ definition, input: parsed })
      if (!submission.current || submission.current.body !== body)
        submission.current = { body, key: crypto.randomUUID() }
      const result = await api.submit(
        definition,
        parsed as Record<string, unknown>,
        submission.current.key,
      )
      rememberRun(result.run.id, definition)
      setPendingChanges(false)
      navigate(`/runs/${result.run.id}`)
    } catch (e) {
      setError(errorMessage(e))
    } finally {
      setBusy(false)
    }
  }
  return (
    <div className="editor-page">
      <header className="page-header editor-header">
        <div>
          <button className="text-button" onClick={back}>
            <ArrowLeft size={15} />
            工作流
          </button>
          <h1>
            {name}
            <span className="save-indicator">
              {dirty ? '未保存' : `已保存 · v${record?.version}`}
            </span>
          </h1>
        </div>
        <div className="actions">
          <button
            className="button secondary"
            disabled={busy}
            onClick={() => void act('save')}
          >
            <Save size={16} />
            保存
          </button>
          <button
            className="button secondary"
            disabled={busy}
            onClick={() => void act('validate')}
          >
            <CheckCheck size={16} />
            校验
          </button>
          <button
            className="button primary"
            disabled={busy}
            onClick={() => void act('run')}
          >
            <Play size={16} />
            执行
          </button>
        </div>
      </header>
      <ErrorBanner message={error} />
      {error.includes('版本') && (
        <div className="conflict-actions">
          <button className="text-button" onClick={() => void act('copy')}>
            另存为新草稿
          </button>
          <button
            className="text-button"
            onClick={() => {
              if (confirm('放弃本地修改，加载最新版本？')) location.reload()
            }}
          >
            加载最新版本
          </button>
        </div>
      )}
      {validation && (
        <div
          className={`validation-result ${validation.valid ? 'valid' : 'invalid'}`}
          role="status"
        >
          {validation.valid ? (
            `校验通过 · ${validation.topological_order?.length || 0} 个节点`
          ) : (
            <>
              <strong>校验未通过</strong>
              <ul>
                {validation.errors?.map((e, i) => (
                  <li key={i}>{e}</li>
                ))}
              </ul>
            </>
          )}
        </div>
      )}
      <fieldset disabled={busy} className="editor-workspace">
        <aside className="palette">
          <h2>添加节点</h2>
          <p>拖入画布，或点击添加</p>
          {[
            {
              type: 'llm',
              label: '模型生成',
              Icon: Sparkles,
              text: '提示词与模型调用',
            },
            {
              type: 'http',
              label: 'HTTP 请求',
              Icon: Globe,
              text: '连接外部服务',
            },
          ].map(({ type, label, Icon, text }) => (
            <button
              key={type}
              className="palette-node"
              draggable={!busy}
              onDragStart={(e) =>
                e.dataTransfer.setData('application/aetherflow', type)
              }
              onClick={() => add(type)}
            >
              <Icon size={19} />
              <strong>{label}</strong>
              <small>{text}</small>
              <Plus size={13} />
            </button>
          ))}
          <div className="palette-note">
            从节点右侧连接点拖向下一节点左侧，建立执行依赖。
          </div>
          <button
            className="text-button"
            onClick={() => {
              setRaw(JSON.stringify(serialize(base, nodes, edges), null, 2))
              setModal('json')
            }}
          >
            <Code2 size={15} />
            编辑定义 JSON
          </button>
        </aside>
        <div
          className="canvas"
          onDragOver={(e) => e.preventDefault()}
          onDrop={(e) => {
            e.preventDefault()
            if (busy) return
            const type = e.dataTransfer.getData('application/aetherflow')
            if (['llm', 'http'].includes(type))
              add(
                type,
                flow?.screenToFlowPosition({ x: e.clientX, y: e.clientY }),
              )
          }}
        >
          <div className="canvas-label">
            <span className="live-dot" />
            DAG 编辑器{' '}
            <span>
              {nodes.length} 个节点 · {edges.length} 条依赖
            </span>
          </div>
          <ReactFlow
            colorMode="dark"
            nodes={nodes}
            edges={edges}
            nodeTypes={nodeTypes}
            nodesDraggable={!busy}
            nodesConnectable={!busy}
            onInit={setFlow}
            onNodesChange={(changes) => {
              onNodesChange(changes)
              if (
                changes.some(
                  (c) => c.type === 'position' || c.type === 'remove',
                )
              )
                touch()
            }}
            onEdgesChange={(changes) => {
              onEdgesChange(changes)
              if (changes.some((c) => c.type === 'remove')) touch()
            }}
            onConnect={connect}
            onNodeClick={(_, n) => setSelected(n.id)}
            onPaneClick={() => setSelected(undefined)}
            fitView
            minZoom={0.3}
            maxZoom={1.5}
            deleteKeyCode={busy ? null : ['Backspace', 'Delete']}
          >
            <Background gap={22} size={1} />
            <Controls showInteractive={false} />
          </ReactFlow>
          <button
            className="canvas-arrange button secondary small"
            onClick={() => {
              const arranged = arrange(serialize(base, nodes, edges))
              setNodes(arranged.nodes)
              touch()
              requestAnimationFrame(() => void flow?.fitView())
            }}
          >
            <LayoutGrid size={14} />
            自动布局
          </button>
        </div>
        <form
          className="inspector"
          ref={form}
          onSubmit={(e) => e.preventDefault()}
          key={`${selected || 'workflow'}-${jsonRevision}`}
        >
          <div className="inspector-heading">
            <div>
              <h2>{node ? '节点配置' : '工作流配置'}</h2>
              <p className="inspector-subtitle">
                {node ? `正在编辑 ${node.id}` : '选择节点以编辑节点配置'}
              </p>
            </div>
            {node && (
              <button
                type="button"
                className="icon-button danger"
                aria-label="删除选中节点"
                onClick={() => {
                  setNodes((all) => all.filter((n) => n.id !== selected))
                  setEdges((all) =>
                    all.filter(
                      (e) => e.source !== selected && e.target !== selected,
                    ),
                  )
                  setSelected(undefined)
                  setInvalidFields((all) =>
                    Object.fromEntries(
                      Object.entries(all).filter(
                        ([key]) => !key.startsWith(`${selected}:`),
                      ),
                    ),
                  )
                  touch()
                }}
              >
                <Trash2 size={16} />
              </button>
            )}
          </div>
          {node ? (
            <>
              <Field label="节点标识">
                <input value={node.id} readOnly />
              </Field>
              <Field label="节点类型">
                <input value={node.data.definition.type} readOnly />
              </Field>
              {node.data.definition.type === 'http' ? (
                <>
                  <Field label="请求地址">
                    <input
                      type="url"
                      required
                      value={node.data.definition.url || ''}
                      placeholder="https://api.example.com/data"
                      onChange={(e) => patch({ url: e.target.value })}
                    />
                  </Field>
                  <Field label="请求方法">
                    <select
                      value={node.data.definition.method || 'GET'}
                      onChange={(e) => patch({ method: e.target.value })}
                    >
                      {['GET', 'POST', 'PUT', 'PATCH', 'DELETE', 'HEAD'].map(
                        (x) => (
                          <option key={x}>{x}</option>
                        ),
                      )}
                    </select>
                  </Field>
                  <JsonField
                    drafts={jsonDrafts}
                    draftKey={selected || ''}
                    onText={(key, text) =>
                      setJsonDrafts((all) => ({ ...all, [key]: text }))
                    }
                    onValidity={(valid, label) => {
                      setInvalidFields((all) => ({
                        ...all,
                        [`${selected}:${label}`]: !valid,
                      }))
                      touch()
                    }}
                    label="请求头"
                    value={node.data.definition.headers}
                    onChange={(v) =>
                      patch({ headers: v as Record<string, string> })
                    }
                  />
                  <JsonField
                    drafts={jsonDrafts}
                    draftKey={selected || ''}
                    onText={(key, text) =>
                      setJsonDrafts((all) => ({ ...all, [key]: text }))
                    }
                    onValidity={(valid, label) => {
                      setInvalidFields((all) => ({
                        ...all,
                        [`${selected}:${label}`]: !valid,
                      }))
                      touch()
                    }}
                    label="请求体"
                    value={node.data.definition.body}
                    onChange={(v) => patch({ body: v })}
                  />
                </>
              ) : (
                <>
                  <Field label="模型" help="留空使用后端默认模型">
                    <input
                      value={node.data.definition.model || ''}
                      placeholder="后端默认模型"
                      onChange={(e) => patch({ model: e.target.value })}
                    />
                  </Field>
                  <Field label="提示词">
                    <textarea
                      rows={7}
                      required
                      value={node.data.definition.prompt || ''}
                      onChange={(e) => patch({ prompt: e.target.value })}
                    />
                  </Field>
                  <Field label="系统提示词">
                    <textarea
                      rows={3}
                      value={node.data.definition.system_prompt || ''}
                      onChange={(e) => patch({ system_prompt: e.target.value })}
                    />
                  </Field>
                </>
              )}
              <Field label="超时" help="例如 30s、2m">
                <input
                  value={node.data.definition.timeout || ''}
                  onChange={(e) => patch({ timeout: e.target.value })}
                />
              </Field>
              <Field label="最大尝试次数">
                <input
                  type="number"
                  min={1}
                  max={100}
                  value={node.data.definition.retry?.max_attempts || 1}
                  onChange={(e) =>
                    patch({
                      retry: {
                        ...node.data.definition.retry,
                        max_attempts: Number(e.target.value),
                      },
                    })
                  }
                />
              </Field>
              <JsonField
                drafts={jsonDrafts}
                draftKey={selected || ''}
                onText={(key, text) =>
                  setJsonDrafts((all) => ({ ...all, [key]: text }))
                }
                onValidity={(valid, label) => {
                  setInvalidFields((all) => ({
                    ...all,
                    [`${selected}:${label}`]: !valid,
                  }))
                  touch()
                }}
                label="输入绑定"
                value={node.data.definition.inputs}
                onChange={(v) => patch({ inputs: v as WorkflowNode['inputs'] })}
                help="使用定义 JSON 配置高级执行策略。"
              />
            </>
          ) : (
            <>
              <Field label="草稿名称">
                <input
                  required
                  maxLength={200}
                  value={name}
                  onChange={(e) => {
                    setName(e.target.value)
                    touch()
                  }}
                />
              </Field>
              <Field label="说明">
                <textarea
                  rows={3}
                  value={description}
                  onChange={(e) => {
                    setDescription(e.target.value)
                    touch()
                  }}
                />
              </Field>
              <Field label="工作流标识">
                <input
                  required
                  value={base.name || ''}
                  onChange={(e) => {
                    setBase({ ...base, name: e.target.value })
                    touch()
                  }}
                />
              </Field>
              <p className="inspector-hint">
                点击画布中的节点，编辑提示词、请求与输入绑定。画布位置保存在此浏览器中。
              </p>
            </>
          )}
        </form>
      </fieldset>
      {modal === 'json' && (
        <Modal title="工作流定义" wide onClose={() => setModal(undefined)}>
          <ErrorBanner message={error} />
          <p className="muted">
            保留完整定义，可配置输入声明、重试和恢复策略。
          </p>
          <textarea
            className="code-input raw-editor"
            value={raw}
            onChange={(e) => setRaw(e.target.value)}
            spellCheck={false}
          />
          <div className="modal-actions">
            <button
              className="button secondary"
              onClick={() => setModal(undefined)}
            >
              取消
            </button>
            <button
              className="button primary"
              onClick={() => {
                try {
                  const value = readDefinition(JSON.parse(raw))
                  const graph = arrange(value)
                  setBase(value)
                  setInvalidFields({})
                  setJsonDrafts({})
                  setJsonRevision((v) => v + 1)
                  setNodes(graph.nodes)
                  setEdges(graph.edges)
                  setSelected(undefined)
                  touch()
                  setModal(undefined)
                } catch (e) {
                  setError(errorMessage(e))
                }
              }}
            >
              应用定义
            </button>
          </div>
        </Modal>
      )}
      {modal === 'run' && (
        <Modal title="执行工作流" onClose={() => !busy && setModal(undefined)}>
          <p>本次执行将使用已保存的定义。模型调用可能产生费用。</p>
          <Field label="执行输入 · JSON 对象">
            <textarea
              className="code-input"
              rows={8}
              value={input}
              onChange={(e) => setInput(e.target.value)}
            />
          </Field>
          <ErrorBanner message={error} />
          <div className="modal-actions">
            <button
              className="button secondary"
              disabled={busy}
              onClick={() => setModal(undefined)}
            >
              取消
            </button>
            <button
              className="button primary"
              disabled={busy}
              onClick={() => void execute()}
            >
              {busy ? '提交中…' : '开始执行'}
            </button>
          </div>
        </Modal>
      )}
    </div>
  )
}
