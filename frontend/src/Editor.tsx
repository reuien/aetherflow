import {
  basicNode,
  checkInput,
  defaultInput,
  helloWorld,
  branchExample,
  extractExample,
  repositoryExample,
  repositoryLookup,
  parameters,
} from './workflowBasics'
import { RunFields, StartFields } from './WorkflowFields'
import { NodeDebug, type DebugResult } from './NodeDebug'
import { CanvasRunTerminal, CanvasRunWorkspace } from './CanvasRunTerminal'
import { DataNodeConfig } from './DataNodeConfig'
import '@xyflow/react/dist/style.css'
import { useEffect, useId, useRef, useState } from 'react'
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
  Braces,
  Trash2,
  ArrowLeft,
  ChevronDown,
  LayoutGrid,
  PanelLeft,
  PanelRight,
  X,
  Terminal,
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
  branchEdge,
  emptyWorkflow,
  designNode,
  singleStep,
  dataPipeline,
  dataPresets,
  wouldCycle,
  type CanvasNode,
} from './graph'
import { nodePalette, nodePresentation } from './nodePresentation'
import { FlowNode } from './FlowNode'
import { CredentialPicker } from './CredentialPicker'
import { credentialConflict } from './credentialApi'
import { RequestHeaders } from './RequestHeaders'
import {
  headerDraftFrom,
  validateHeaderDraft,
  type HeaderDraft,
} from './headerDraft'
import { setPendingChanges } from './navigation'
import {
  lastCanvasRun,
  rememberCanvasRun,
  takeCanvasReturn,
} from './canvasRunNavigation'
import type { Draft, Run, Validation, WorkflowNode } from './types'
import './editor.css'

const dragFormat = 'application/aetherflow'
// Match the default workflow card footprint in flow coordinates.
const card = { width: 222, height: 110 }
function dropPoint(rect: DOMRect, x: number, y: number, zoom: number) {
  const insetX = Math.min(rect.width, card.width * zoom) / 2
  const insetY = Math.min(rect.height, card.height * zoom) / 2
  return {
    left: Math.max(insetX, Math.min(x - rect.left, rect.width - insetX)),
    top: Math.max(insetY, Math.min(y - rect.top, rect.height - insetY)),
    zoom,
  }
}
const nodeTypes = { workflow: FlowNode }
const narrowEditor = '(max-width: 760px)'
type Panel = 'palette' | 'inspector'

function ConnectionLabel({ node }: { node: CanvasNode }) {
  const { Icon, label } = nodePresentation(node.data.definition.type)
  return (
    <span className="connection-label">
      <Icon size={14} aria-hidden />
      {label} · {node.id}
    </span>
  )
}

function ExitMenu({
  dirty,
  busy,
  onSave,
  onDiscard,
}: {
  dirty: boolean
  busy: boolean
  onSave: () => void
  onDiscard: () => void
}) {
  const id = useId()
  const root = useRef<HTMLDivElement>(null)
  const trigger = useRef<HTMLButtonElement>(null)
  const [open, setOpen] = useState(false)
  useEffect(() => {
    if (!open) return
    const dismiss = (event: PointerEvent) => {
      if (event.target instanceof Node && !root.current?.contains(event.target))
        setOpen(false)
    }
    document.addEventListener('pointerdown', dismiss)
    return () => document.removeEventListener('pointerdown', dismiss)
  }, [open])

  return (
    <div
      className="editor-exit"
      ref={root}
      onPointerEnter={(event) => {
        if (event.pointerType === 'mouse') setOpen(true)
      }}
      onPointerLeave={(event) => {
        if (
          event.pointerType === 'mouse' &&
          !event.currentTarget.querySelector(':focus-visible')
        )
          setOpen(false)
      }}
      onBlur={(event) => {
        if (
          event.relatedTarget &&
          !event.currentTarget.contains(event.relatedTarget)
        )
          setOpen(false)
      }}
      onKeyDown={(event) => {
        if (event.key === 'Escape' && open) {
          event.stopPropagation()
          trigger.current?.focus()
          setOpen(false)
        }
      }}
    >
      <button
        ref={trigger}
        type="button"
        className="editor-tool editor-exit-trigger"
        aria-label="退出编辑选项"
        aria-expanded={open}
        aria-controls={id}
        onFocus={(event) => {
          if (event.currentTarget.matches(':focus-visible')) setOpen(true)
        }}
        onClick={() => setOpen(true)}
      >
        <ArrowLeft size={15} aria-hidden />
        <ChevronDown size={12} aria-hidden />
      </button>
      <div className="editor-exit-options" id={id} hidden={!open}>
        <button
          type="button"
          disabled={busy}
          onClick={() => {
            trigger.current?.focus()
            setOpen(false)
            onSave()
          }}
        >
          保存并退出编辑
        </button>
        <button type="button" disabled={busy} onClick={onDiscard}>
          直接退出编辑
          {dirty && <small>丢弃未保存的修改</small>}
        </button>
      </div>
    </div>
  )
}

const templates = [
  {
    label: 'Hello World',
    note: '离线 · 输入名字，生成问候语并输出',
    create: helloWorld,
  },
  {
    label: 'IF / ELSE 分支',
    note: '离线 · 调整年龄，观察分支跳过与汇聚',
    create: branchExample,
  },
  {
    label: '提取输入字段',
    note: '离线 · JSON Pointer 与结构化结果',
    create: extractExample,
  },
  {
    label: '查询 GitHub 仓库',
    note: '仅访问 GitHub · 运行时填写组织和仓库名',
    create: repositoryLookup,
  },
  {
    label: '版本更新分析',
    note: 'GitHub + 模型 · 最新 Release 与可选 README',
    create: () => repositoryExample(true),
  },
  {
    label: '开源项目调研',
    note: 'GitHub + 模型 · etcd 元数据与可选 README',
    create: repositoryExample,
  },
  {
    label: '发布标签分析',
    note: 'GitHub + 模型 · 提取、过滤、合并',
    create: () => structuredClone(dataPipeline),
  },
  {
    label: '单步模型',
    note: '需要模型密钥',
    create: () => structuredClone(singleStep),
  },
]
export function Editor({
  seed,
  draft,
  navigate,
}: {
  seed?: Draft['definition']
  draft?: Draft
  navigate: (path: string) => void
}) {
  const initial = useRef(
    arrange(
      draft?.definition || seed || emptyWorkflow,
      readPositions(draft?.id),
    ),
  )
  const [nodes, setNodes, onNodesChange] = useNodesState(initial.current.nodes)
  const [edges, setEdges, onEdgesChange] = useEdgesState(initial.current.edges)
  const [base, setBase] = useState(draft?.definition || seed || emptyWorkflow)
  const [record, setRecord] = useState(draft)
  const [name, setName] = useState(draft?.name || seed?.name || '未命名工作流')
  const [description, setDescription] = useState(draft?.description || '')
  const [selected, setSelected] = useState<string>()
  const [dirty, setDirty] = useState(!draft)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const [canvasRun, setCanvasRun] = useState<Run>()
  const [terminalOpen, setTerminalOpen] = useState(false)
  const [terminalMessage, setTerminalMessage] = useState('')
  const terminalToggle = useRef<HTMLButtonElement>(null)
  const returningRun = useRef<
    { workflowId: string; runId: string; open: boolean } | undefined
  >(undefined)
  const runSelection = useRef(0)
  useEffect(() => {
    if (!draft?.id) return
    // Cache the consumed intent for Strict Mode's effect replay, not for subsequent updates.
    if (returningRun.current?.workflowId !== draft.id) {
      const requested = takeCanvasReturn(draft.id)
      const runId = requested || lastCanvasRun(draft.id)
      if (!runId) return
      returningRun.current = { workflowId: draft.id, runId, open: !!requested }
    }
    const restored = returningRun.current
    const controller = new AbortController()
    const selection = ++runSelection.current
    if (restored.open) setTerminalOpen(true)
    setTerminalMessage('正在加载原运行结果…')
    void api
      .run(restored.runId, controller.signal)
      .then((run) => {
        if (controller.signal.aborted || selection !== runSelection.current)
          return
        setCanvasRun(run)
        setTerminalMessage('')
      })
      .catch(() => {
        if (!controller.signal.aborted && selection === runSelection.current)
          setTerminalMessage(
            '原运行结果暂不可用，可返回执行记录查看；当前草稿仍可正常编辑。',
          )
      })
    return () => controller.abort()
  }, [draft?.id])
  const [validation, setValidation] = useState<Validation>()
  const [modal, setModal] = useState<'json' | 'run' | 'config' | 'templates'>()
  const [copied, setCopied] = useState('')
  const [raw, setRaw] = useState('')
  const [input, setInput] = useState('{}')
  const [flow, setFlow] = useState<ReactFlowInstance<CanvasNode>>()
  const [dragType, setDragType] = useState('')
  const [preview, setPreview] = useState<{
    left: number
    top: number
    zoom: number
  }>()
  const [connecting, setConnecting] = useState<string>()
  const origin = nodes.find((n) => n.id === connecting)
  const [narrow, setNarrow] = useState(() => matchMedia(narrowEditor).matches)
  const [desktopPanels, setDesktopPanels] = useState({
    palette: true,
    inspector: false,
  })
  const [mobilePanel, setMobilePanel] = useState<Panel>()
  const paletteOpen = narrow ? mobilePanel === 'palette' : desktopPanels.palette
  const inspectorOpen = narrow
    ? mobilePanel === 'inspector'
    : desktopPanels.inspector
  const paletteToggle = useRef<HTMLButtonElement>(null)
  const inspectorToggle = useRef<HTMLButtonElement>(null)
  const revealInvalidField = useRef(false)
  useEffect(() => {
    const media = matchMedia(narrowEditor)
    const change = () => setNarrow(media.matches)
    media.addEventListener('change', change)
    return () => media.removeEventListener('change', change)
  }, [])
  function showPanel(panel: Panel, open: boolean) {
    if (narrow) setMobilePanel(open ? panel : undefined)
    else setDesktopPanels((current) => ({ ...current, [panel]: open }))
  }
  function closePanel(panel: Panel) {
    showPanel(panel, false)
    const toggle = panel === 'palette' ? paletteToggle : inspectorToggle
    toggle.current?.focus()
  }
  const createKey = useRef(crypto.randomUUID())
  const submission = useRef<{ body: string; key: string } | null>(null)
  const [invalidFields, setInvalidFields] = useState<Record<string, boolean>>(
    {},
  )
  const [jsonDrafts, setJsonDrafts] = useState<Record<string, string>>({})
  const [headerDrafts, setHeaderDrafts] = useState(
    () => new Map<string, HeaderDraft>(),
  )
  const preparedRun = useRef<Draft['definition'] | null>(null)
  useEffect(() => {
    const live = new Set(nodes.map((n) => n.id))
    const keep = ([key]: [string, unknown]) => live.has(key.split(':')[0])
    setInvalidFields((all) =>
      Object.fromEntries(Object.entries(all).filter(keep)),
    )
    setJsonDrafts((all) => Object.fromEntries(Object.entries(all).filter(keep)))
    setHeaderDrafts(
      (all) => new Map(Array.from(all).filter(([id]) => live.has(id))),
    )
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
  useEffect(() => {
    if (inspectorOpen && !busy && revealInvalidField.current) {
      revealInvalidField.current = false
      form.current?.reportValidity()
    }
  }, [inspectorOpen, busy])
  const node = nodes.find((n) => n.id === selected)
  const inspectorType = node && nodePresentation(node.data.definition.type)
  const design = node && designNode(node.data.definition.type)
  const [samples, setSamples] = useState(new Map<string, DebugResult>())
  const touch = () => {
    setDirty(true)
    setValidation(undefined)
    preparedRun.current = null
  }
  function leaveEditor() {
    setPendingChanges(false)
    navigate('/workflows')
  }
  function add(type: string, position?: { x: number; y: number }) {
    if (
      ['start', 'output'].includes(type) &&
      nodes.some((n) => n.data.definition.type === type)
    ) {
      setError('开始和输出节点分别只能添加一个。')
      return
    }
    let index = 1
    while (nodes.some((n) => n.id === `${type}_${index}`)) index++
    const id = `${type}_${index}`
    const nodePosition = position || { x: 64, y: 88 + nodes.length * 156 }
    const definition: WorkflowNode = ['start', 'template', 'output'].includes(
      type,
    )
      ? basicNode(type, id)
      : type === 'http'
        ? { id, type, method: 'GET', url: '', timeout: '30s' }
        : type === 'llm'
          ? { id, type, prompt: '', timeout: '60s' }
          : {
              id,
              type,
              body:
                type === 'merge'
                  ? { strategy: 'summary' }
                  : type === 'filter' || type === 'if'
                    ? { path: '', operator: 'exists' }
                    : { path: '' },
              execution_policy: 'replay_safe',
            }
    setNodes((n) => [
      ...n,
      { id, type: 'workflow', position: nodePosition, data: { definition } },
    ])
    setSelected(id)
    if (!position) showPanel('inspector', true)
    else if (narrow) setMobilePanel(undefined)
    touch()
    if (!position && flow) {
      void flow.setCenter(
        nodePosition.x + card.width / 2,
        nodePosition.y + card.height / 2,
        {
          zoom: flow.getZoom(),
          duration: 200,
        },
      )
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
  const [bodyRevision, bumpBodyRevision] = useState(0)
  function unlink(removed: typeof edges) {
    const affected = new Set<string>()
    const next = nodes.map((n) => {
      const def = n.data.definition
      const paths = def.body?.paths
      if (
        def.type !== 'merge' ||
        !paths ||
        typeof paths !== 'object' ||
        Array.isArray(paths)
      )
        return n
      const rest = { ...paths } as Record<string, unknown>
      for (const edge of removed)
        if (
          edge.target === n.id &&
          Object.prototype.hasOwnProperty.call(rest, edge.source)
        ) {
          delete rest[edge.source]
          affected.add(n.id)
        }
      return affected.has(n.id)
        ? {
            ...n,
            data: {
              ...n.data,
              definition: { ...def, body: { ...def.body, paths: rest } },
            },
          }
        : n
    })
    if (!affected.size) return
    setNodes((all) =>
      all.map((n) =>
        affected.has(n.id) ? (next.find((x) => x.id === n.id) ?? n) : n,
      ),
    )
    setJsonDrafts((all) => {
      const copy = { ...all }
      for (const id of affected)
        if (!invalidFields[id + ':data']) delete copy[id + ':data:节点参数']
      return copy
    })
    bumpBodyRevision((x) => x + 1)
  }
  function connect(connection: Connection) {
    if (
      edges.some(
        (e) =>
          e.target === connection.target &&
          (e.source === connection.source ||
            (connection.sourceHandle && e.sourceHandle)),
      )
    ) {
      setError(
        '同一上游只需连接一次，每个目标最多接收一个条件端口。请先断开原连线。',
      )
      return
    }
    const targetType = designNode(
      nodes.find((n) => n.id === connection.target)?.data.definition.type ?? '',
    )?.type
    if (
      targetType &&
      targetType !== 'merge' &&
      edges.some((e) => e.target === connection.target)
    ) {
      setError('提取、过滤与分支仅支持一路输入，请在属性面板切换上游。')
      return
    }
    if (wouldCycle(connection.source, connection.target, edges)) {
      setError('这条连线会形成环，请调整依赖方向。')
      return
    }
    const target = nodes.find((n) => n.id === connection.target)?.data
      .definition
    if (
      target?.type === 'output' &&
      (target.body?.fields as Record<string, unknown>)?.message === '' &&
      !edges.some((e) => e.target === target.id)
    ) {
      setNodes((all) =>
        all.map((n) =>
          n.id !== target.id
            ? n
            : {
                ...n,
                data: {
                  ...n.data,
                  definition: {
                    ...target,
                    body: {
                      fields: {
                        message: '{{dependencies.' + connection.source + '}}',
                      },
                    },
                  },
                },
              },
        ),
      )
      bumpBodyRevision((x) => x + 1)
    }
    setEdges((all) =>
      addEdge(
        {
          ...connection,
          ...branchEdge(connection.sourceHandle),
          type: 'smoothstep',
        },
        all,
      ),
    )
    setError('')
    touch()
  }
  async function save(copy = false): Promise<Draft | undefined> {
    for (const { id, data } of nodes) {
      if (
        data.definition.credential_id &&
        credentialConflict(data.definition)
      ) {
        setSelected(id)
        showPanel('inspector', true)
        throw new Error(
          '节点 ' + id + ' 已绑定凭据，请移除冲突的鉴权请求头或幂等头。',
        )
      }
      if (data.definition.type !== 'http') continue
      const result = validateHeaderDraft(
        headerDrafts.get(id) ?? headerDraftFrom(data.definition.headers),
      )
      if ('error' in result) {
        setSelected(id)
        showPanel('inspector', true)
        throw new Error(`节点 ${id} 的请求头：${result.error}`)
      }
    }
    if (Object.values(invalidFields).some(Boolean))
      throw new Error('请修正节点配置中的 JSON 格式错误后保存。')
    if (!name.trim()) throw new Error('请填写草稿名称。')
    if (!form.current) return
    if (!form.current.checkValidity()) {
      if (inspectorOpen) form.current.reportValidity()
      else {
        revealInvalidField.current = true
        showPanel('inspector', true)
      }
      return
    }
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
  async function act(
    action: 'save' | 'validate' | 'run' | 'copy' | 'save-exit',
  ) {
    if (busy) return
    setBusy(true)
    setError('')
    if (action === 'run') {
      runSelection.current++
      setTerminalOpen(true)
      setCanvasRun(undefined)
      setTerminalMessage('正在保存并校验工作流…')
    }
    try {
      const saved = await save(action === 'copy')
      if (!saved) {
        if (action === 'run')
          setTerminalMessage('请修正工作流配置后重试，尚未发起运行。')
        return
      }
      if (action === 'save-exit') {
        leaveEditor()
        return
      }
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
        if (action === 'run' && !result.valid)
          setTerminalMessage(
            '校验未通过，尚未发起运行。\n' + result.errors.join('\n'),
          )
        if (action === 'run' && result.valid) {
          preparedRun.current = saved.definition
          setInput(defaultInput(saved.definition))
          setTerminalMessage('等待确认执行输入…')
          setModal('run')
        }
      }
    } catch (e) {
      setError(errorMessage(e))
      if (action === 'run')
        setTerminalMessage('执行准备失败: ' + errorMessage(e))
    } finally {
      setBusy(false)
    }
  }
  function applyDefinition(value: Draft['definition']) {
    setSamples(new Map())
    setError('')
    setCopied('')
    const graph = arrange(value)
    setBase(value)
    setInvalidFields({})
    setJsonDrafts({})
    setHeaderDrafts(new Map())
    setJsonRevision((v) => v + 1)
    setNodes(graph.nodes)
    setEdges(graph.edges)
    setSelected(undefined)
    touch()
    setModal(undefined)
  }
  async function execute() {
    if (busy) return
    setTerminalOpen(true)
    setTerminalMessage('正在提交工作流…')
    setBusy(true)
    setError('')
    try {
      const parsed: unknown = JSON.parse(input)
      if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed))
        throw new Error('执行输入必须是 JSON 对象。')
      const definition = preparedRun.current
      if (!definition) throw new Error('工作流已修改，请重新校验后执行。')
      checkInput(definition, parsed as Record<string, unknown>)
      const body = JSON.stringify({ definition, input: parsed })
      if (!submission.current || submission.current.body !== body)
        submission.current = { body, key: crypto.randomUUID() }
      setModal(undefined)
      const result = await api.submit(
        definition,
        parsed as Record<string, unknown>,
        submission.current.key,
      )
      rememberRun(result.run.id, definition)
      if (record?.id) rememberCanvasRun(result.run.id, record.id)
      setCanvasRun(result.run)
      submission.current = null
      setTerminalMessage('')
    } catch (e) {
      setError(errorMessage(e))
      setTerminalMessage('运行提交失败: ' + errorMessage(e))
    } finally {
      setBusy(false)
    }
  }
  function cancelRunInput() {
    if (busy) return
    setModal(undefined)
    setTerminalMessage('已取消输入，尚未发起运行。')
  }
  return (
    <div className="editor-page">
      <header className="editor-toolbar">
        <ExitMenu
          dirty={dirty}
          busy={busy}
          onSave={() => void act('save-exit')}
          onDiscard={leaveEditor}
        />
        <div className="editor-identity">
          <h1>
            <button
              type="button"
              className="text-button"
              title="工作流配置"
              onClick={() => setModal('config')}
            >
              {name}
            </button>
          </h1>
          <span className="editor-save-state" data-dirty={dirty} role="status">
            <span>{dirty ? '未保存' : `v${record?.version}`}</span>
          </span>
        </div>
        <div className="editor-tools" role="group" aria-label="面板">
          <button
            type="button"
            ref={paletteToggle}
            className="editor-tool"
            aria-expanded={paletteOpen}
            aria-controls="editor-palette"
            aria-label="节点库"
            title="节点库"
            onClick={() => showPanel('palette', !paletteOpen)}
          >
            <PanelLeft size={15} aria-hidden />
          </button>
          <button
            type="button"
            ref={inspectorToggle}
            className="editor-tool"
            aria-expanded={inspectorOpen}
            aria-controls="editor-inspector"
            aria-label="配置面板"
            title="配置面板"
            onClick={() =>
              node ? showPanel('inspector', !inspectorOpen) : setModal('config')
            }
          >
            <PanelRight size={15} aria-hidden />
          </button>
        </div>
        <div className="editor-tools" role="group" aria-label="工作流操作">
          {terminalMessage || canvasRun ? (
            <button
              type="button"
              ref={terminalToggle}
              className="editor-tool"
              aria-label="画布终端"
              title="画布终端"
              aria-expanded={terminalOpen}
              aria-controls="canvas-run-terminal"
              onClick={() => setTerminalOpen((open) => !open)}
            >
              <Terminal size={15} aria-hidden />
              <span>终端</span>
            </button>
          ) : null}
          <button
            className="editor-tool"
            aria-label="保存"
            title="保存"
            disabled={busy}
            onClick={() => void act('save')}
          >
            <Save size={15} aria-hidden />
            <span>保存</span>
          </button>
          <button
            className="editor-tool"
            aria-label="校验"
            title="校验"
            disabled={busy}
            onClick={() => void act('validate')}
          >
            <CheckCheck size={15} aria-hidden />
            <span>校验</span>
          </button>
          <button
            className="editor-tool editor-run"
            aria-label="执行"
            title="执行"
            disabled={busy}
            onClick={() => void act('run')}
          >
            <Play size={15} aria-hidden />
            <span>执行</span>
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
      <CanvasRunWorkspace
        busy={busy}
        terminal={
          <CanvasRunTerminal
            name={name}
            run={canvasRun}
            message={terminalMessage}
            open={terminalOpen}
            close={() => {
              setTerminalOpen(false)
              terminalToggle.current?.focus()
            }}
          />
        }
      >
        <aside className="palette" id="editor-palette" hidden={!paletteOpen}>
          <div className="editor-panel-heading">
            <h2>节点库</h2>
            <button
              type="button"
              className="editor-tool editor-panel-close"
              aria-label="收起节点库"
              onClick={() => closePanel('palette')}
            >
              <X size={14} aria-hidden />
            </button>
          </div>
          {nodePalette.map(({ type, label, Icon, description }) => (
            <button
              key={type}
              className={`palette-node node-kind-${type}`}
              aria-label={`添加${label}`}
              title={`点击或拖入画布添加${label}`}
              draggable={!busy}
              onDragStart={(e) => {
                e.dataTransfer.effectAllowed = 'copy'
                e.dataTransfer.setData(dragFormat, type)
                setDragType(type)
              }}
              onDragEnd={() => {
                setDragType('')
                setPreview(undefined)
              }}
              onClick={() => add(type)}
            >
              <Icon size={17} aria-hidden />
              <span>
                <strong>{label}</strong>
                <small>{description}</small>
              </span>
              <Plus size={13} aria-hidden />
            </button>
          ))}
          <div className="palette-section">工作流定义</div>
          <button
            className="palette-node editor-definition"
            onClick={() => {
              setRaw(JSON.stringify(serialize(base, nodes, edges), null, 2))
              setModal('json')
            }}
          >
            <Braces size={17} aria-hidden />
            <span>定义 JSON</span>
          </button>
        </aside>
        <div
          className="canvas"
          onDragOver={(e) => {
            if (
              busy ||
              !flow ||
              !dragType ||
              !e.dataTransfer.types.includes(dragFormat)
            )
              return
            e.preventDefault()
            e.dataTransfer.dropEffect = 'copy'
            const rect = e.currentTarget.getBoundingClientRect()
            setPreview(dropPoint(rect, e.clientX, e.clientY, flow.getZoom()))
          }}
          onDragLeave={(e) => {
            if (!(
              e.relatedTarget instanceof Node &&
              e.currentTarget.contains(e.relatedTarget)
            ))
              setPreview(undefined)
          }}
          onDrop={(e) => {
            e.preventDefault()
            setPreview(undefined)
            setDragType('')
            const type = e.dataTransfer.getData(dragFormat)
            if (
              busy ||
              !flow ||
              type !== dragType ||
              !nodePalette.some((item) => item.type === type)
            )
              return
            const rect = e.currentTarget.getBoundingClientRect()
            const point = dropPoint(rect, e.clientX, e.clientY, flow.getZoom())
            const position = flow.screenToFlowPosition({
              x: point.left + rect.left,
              y: point.top + rect.top,
            })
            add(type, {
              x: position.x - card.width / 2,
              y: position.y - card.height / 2,
            })
          }}
        >
          {preview && dragType && (
            <div
              className="node-drop-preview"
              style={{
                ...card,
                left: preview.left,
                top: preview.top,
                transform: `translate(-50%, -50%) scale(${preview.zoom})`,
              }}
            >
              松开添加 · {nodePresentation(dragType).label}
            </div>
          )}
          {!nodes.length && !preview && (
            <div className="canvas-start">
              <strong>添加第一个节点</strong>
              {!paletteOpen && (
                <button
                  type="button"
                  className="text-button"
                  onClick={() => showPanel('palette', true)}
                >
                  打开节点库
                </button>
              )}
              <span>点击 + 或拖入节点，也可从离线示例开始。</span>
              <button
                type="button"
                className="button primary small"
                onClick={() => {
                  setName('Hello World')
                  applyDefinition(helloWorld())
                }}
              >
                试用 Hello World
              </button>
              <button
                type="button"
                className="button secondary small"
                onClick={() => {
                  setModal('templates')
                }}
              >
                使用模板
              </button>
            </div>
          )}
          <div className="canvas-label">
            {origin ? (
              <ConnectionLabel node={origin} />
            ) : (
              <>
                {nodes.length} 个节点 <span>·</span> {edges.length} 条依赖
              </>
            )}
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
              if (changes.some((c) => c.type === 'remove')) {
                unlink(
                  edges.filter((e) =>
                    changes.some((c) => c.type === 'remove' && c.id === e.id),
                  ),
                )
                touch()
              }
            }}
            onConnectStart={(_, params) =>
              setConnecting(params.nodeId ?? undefined)
            }
            onConnectEnd={() => setConnecting(undefined)}
            onConnect={connect}
            onNodeClick={(_, n) => {
              setSelected(n.id)
              showPanel('inspector', true)
            }}
            onPaneClick={() => setSelected(undefined)}
            fitView
            minZoom={0.3}
            maxZoom={1.5}
            deleteKeyCode={busy ? null : ['Backspace', 'Delete']}
          >
            <Background gap={22} size={1} />
            <Controls position="bottom-left" showInteractive={false} />
          </ReactFlow>
          <button
            className="canvas-arrange editor-tool"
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
          id="editor-inspector"
          hidden={!node || !inspectorOpen}
          ref={form}
          onSubmit={(e) => e.preventDefault()}
          key={`${selected || 'workflow'}-${jsonRevision}`}
        >
          <div className="editor-panel-heading">
            <div>
              <h2 className="inspector-type">
                {inspectorType ? (
                  <>
                    <inspectorType.Icon size={15} aria-hidden />
                    {inspectorType.label}
                  </>
                ) : (
                  '工作流配置'
                )}
              </h2>
              {node && (
                <p className="inspector-subtitle" title={node.id}>
                  {node.id}
                </p>
              )}
            </div>
            <div className="editor-tools">
              {node && (
                <button
                  type="button"
                  className="editor-tool danger"
                  aria-label="删除选中节点"
                  onClick={() => {
                    unlink(edges.filter((e) => e.source === selected))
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
              <button
                type="button"
                className="editor-tool editor-panel-close"
                aria-label="收起配置面板"
                onClick={() => closePanel('inspector')}
              >
                <X size={14} aria-hidden />
              </button>
            </div>
          </div>
          {node ? (
            <>
              {edges
                .filter((e) => e.target === node.id && e.sourceHandle)
                .map((e) => (
                  <Field key={e.id} label={'执行条件 · ' + e.source}>
                    <select
                      value={e.sourceHandle ?? ''}
                      onChange={(event) => {
                        const branch = event.target.value
                        setEdges((all) =>
                          all.map((item) =>
                            item.id === e.id
                              ? { ...item, ...branchEdge(branch) }
                              : item,
                          ),
                        )
                        touch()
                      }}
                    >
                      <option value="true">True · 条件成立</option>
                      <option value="false">False · 条件不成立</option>
                    </select>
                  </Field>
                ))}
              {edges.filter((e) => e.target === node.id).length > 1 && (
                <Field
                  label="汇聚规则"
                  help="全部上游结束后判断。所有分支均跳过时，本节点也跳过。"
                >
                  <select
                    value={node.data.definition.join ?? 'all_success'}
                    onChange={(e) =>
                      patch({
                        join:
                          e.target.value === 'selected_success'
                            ? 'selected_success'
                            : 'all_success',
                      })
                    }
                  >
                    <option value="all_success">严格 · 全部成功</option>
                    <option value="selected_success">仅要求活跃分支成功</option>
                  </select>
                </Field>
              )}
              <NodeDebug
                key={JSON.stringify([
                  node.id,
                  edges
                    .filter((e) => e.target === node.id)
                    .map((e) => e.source),
                  jsonRevision,
                ])}
                id={node.id}
                definition={serialize(base, nodes, edges)}
                samples={samples}
                invalid={
                  busy ||
                  Object.values(invalidFields).some(Boolean) ||
                  Array.from(headerDrafts.values()).some(
                    (d) => 'error' in validateHeaderDraft(d),
                  )
                }
                remember={(result) =>
                  setSamples((prev) => new Map(prev).set(node.id, result))
                }
              />
              <Field label="节点类型">
                <input value={node.data.definition.type} readOnly />
              </Field>
              {['http', 'llm'].includes(node.data.definition.type) && (
                <CredentialPicker
                  node={node.data.definition}
                  onChange={(credential_id) => patch({ credential_id })}
                />
              )}
              {node.data.definition.type !== 'start' && (
                <details className="variable-help">
                  <summary>可用变量 · 点击复制</summary>
                  <small>
                    仅可引用运行输入和直接上游。支持 .字段名 或 .0 访问数组。URL
                    变量限路径和查询参数。
                  </small>
                  {[
                    ...Object.keys(
                      parameters({
                        ...base,
                        nodes: nodes.map((n) => n.data.definition),
                      }),
                    ).map((k) => 'input.' + k),
                    ...edges
                      .filter((e) => e.target === node.id)
                      .map((e) => 'dependencies.' + e.source),
                  ].map((path) => (
                    <button
                      type="button"
                      className="text-button"
                      key={path}
                      onClick={async () => {
                        try {
                          await navigator.clipboard.writeText(
                            '{{' + path + '}}',
                          )
                          setCopied(path)
                        } catch {
                          setError('无法访问剪贴板，请手动复制变量。')
                        }
                      }}
                    >
                      {'{{' + path + '}}'}
                      {copied === path ? ' ✓' : ''}
                    </button>
                  ))}
                </details>
              )}
              {node.data.definition.type === 'start' ? (
                <StartFields
                  node={node.data.definition}
                  update={(fields) => patch({ body: { fields } })}
                />
              ) : node.data.definition.type === 'template' ? (
                <Field label="文本模板" help="例如 Hello, {{input.name}}!">
                  <textarea
                    rows={5}
                    required
                    value={String(node.data.definition.body?.text ?? '')}
                    onChange={(e) => patch({ body: { text: e.target.value } })}
                  />
                </Field>
              ) : node.data.definition.type === 'output' ? (
                <JsonField
                  key={bodyRevision}
                  label="输出字段"
                  help="整段引用保留数据类型，例如 {{dependencies.greeting}}。"
                  draftKey={node.id}
                  drafts={jsonDrafts}
                  onText={(k, v) =>
                    setJsonDrafts((all) => ({ ...all, [k]: v }))
                  }
                  value={node.data.definition.body?.fields}
                  onChange={(fields) => patch({ body: { fields } })}
                  onValidity={(valid, label) => {
                    setInvalidFields((all) => ({
                      ...all,
                      [node.id + ':' + label]: !valid,
                    }))
                    touch()
                  }}
                />
              ) : design ? (
                <>
                  <Field label="参数预设">
                    <select
                      value=""
                      onChange={(e) => {
                        const body =
                          dataPresets[design.type][Number(e.target.value)][1]
                        patch({ body })
                        setJsonDrafts((prev) => ({
                          ...prev,
                          [node.id + ':data:节点参数']: JSON.stringify(
                            body,
                            null,
                            2,
                          ),
                        }))
                        setInvalidFields((prev) => ({
                          ...prev,
                          [node.id + ':data']: false,
                        }))
                        setJsonRevision((n) => n + 1)
                      }}
                    >
                      <option value="" disabled>
                        选择并填入，可继续编辑
                      </option>
                      {dataPresets[design.type].map(([label], i) => (
                        <option value={i} key={label}>
                          {label}
                        </option>
                      ))}
                    </select>
                  </Field>
                  <fieldset
                    className="data-config"
                    disabled={invalidFields[node.id + ':data']}
                  >
                    <DataNodeConfig
                      node={node}
                      nodes={nodes}
                      edges={edges}
                      type={design.type}
                      update={(body) => {
                        bumpBodyRevision((x) => x + 1)
                        patch({ body })
                        setJsonDrafts((prev) => {
                          const next = { ...prev }
                          delete next[node.id + ':data:节点参数']
                          return next
                        })
                      }}
                      connect={(ids) => {
                        setEdges((all) =>
                          ids.reduce(
                            (list, source) =>
                              addEdge(
                                {
                                  source,
                                  target: node.id,
                                  sourceHandle: null,
                                  ...branchEdge(
                                    all.find(
                                      (e) =>
                                        e.target === node.id &&
                                        e.source === source,
                                    )?.sourceHandle,
                                  ),
                                  targetHandle: null,
                                  type: 'smoothstep',
                                },
                                list,
                              ),
                            all.filter((e) => e.target !== node.id),
                          ),
                        )
                        touch()
                      }}
                    />
                  </fieldset>
                  <details>
                    <summary>高级 JSON</summary>
                    <JsonField
                      key={bodyRevision}
                      label="节点参数"
                      draftKey={`${node.id}:data`}
                      drafts={jsonDrafts}
                      onText={(key, text) =>
                        setJsonDrafts((all) => ({ ...all, [key]: text }))
                      }
                      value={node.data.definition.body}
                      help={design.hint}
                      onChange={(body) => patch({ body })}
                      onValidity={(valid) => {
                        setInvalidFields((all) => ({
                          ...all,
                          [`${node.id}:data`]: !valid,
                        }))
                        touch()
                      }}
                    />
                  </details>
                </>
              ) : node.data.definition.type === 'http' ? (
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
                  <RequestHeaders
                    managed={!!node.data.definition.credential_id}
                    draft={
                      headerDrafts.get(node.id) ??
                      headerDraftFrom(node.data.definition.headers)
                    }
                    savedHeaders={
                      record?.definition.nodes?.find(({ id }) => id === node.id)
                        ?.headers
                    }
                    onChange={(draft, edited) => {
                      setHeaderDrafts((all) => new Map(all).set(node.id, draft))
                      if (!edited) return
                      const result = validateHeaderDraft(draft)
                      if ('headers' in result)
                        patch({ headers: result.headers })
                      else touch()
                    }}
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
                      rows={5}
                      required
                      value={node.data.definition.prompt || ''}
                      onChange={(e) => patch({ prompt: e.target.value })}
                    />
                  </Field>
                  <Field label="系统提示词">
                    <textarea
                      rows={2}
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
              <Field
                label="最大尝试次数"
                help="含首次执行，最多 100 次。仅对暂时性故障退避重试。写请求须声明幂等策略与幂等头。"
              >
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
              {!design &&
                !['start', 'output', 'template'].includes(
                  node.data.definition.type,
                ) && (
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
                    onChange={(v) =>
                      patch({ inputs: v as WorkflowNode['inputs'] })
                    }
                    help="使用定义 JSON 配置高级执行策略。"
                  />
                )}
            </>
          ) : null}
        </form>
      </CanvasRunWorkspace>
      {modal === 'config' && (
        <Modal title="工作流配置" onClose={() => setModal(undefined)}>
          <form
            onSubmit={(event) => {
              event.preventDefault()
              setModal(undefined)
            }}
          >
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
            <button className="button primary">完成</button>
          </form>
        </Modal>
      )}
      {modal === 'templates' && (
        <Modal title="使用模板" onClose={() => setModal(undefined)}>
          <p className="muted">选择后复制到画布，原模板保持不变。</p>
          <div className="starter-fields">
            {templates.map((item) => (
              <button
                key={item.label}
                type="button"
                className="starter-choice"
                onClick={() => {
                  setName(item.label)
                  applyDefinition(item.create())
                }}
              >
                <strong>{item.label}</strong>
                <small>{item.note}</small>
              </button>
            ))}
          </div>
        </Modal>
      )}
      {modal === 'json' && (
        <Modal title="工作流定义" wide onClose={() => setModal(undefined)}>
          <ErrorBanner message={error} />
          <p className="muted">
            保留完整定义，可配置输入声明、重试和恢复策略。
          </p>
          <Field label="从模板载入 JSON">
            <select
              value=""
              onChange={(e) => {
                const definition =
                  templates[Number(e.target.value)]?.create() ?? emptyWorkflow
                setRaw(JSON.stringify(definition, null, 2))
              }}
            >
              <option value="" disabled>
                选择起点（应用后替换画布）
              </option>
              {templates.map((item, i) => (
                <option key={item.label} value={i}>
                  {item.label} · {item.note}
                </option>
              ))}
              <option value="empty">空白画布</option>
            </select>
          </Field>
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
                  applyDefinition(value)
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
        <Modal title="执行工作流" onClose={cancelRunInput}>
          {preparedRun.current && (
            <>
              <p className="muted">
                {preparedRun.current.nodes?.some((n) => n.type === 'llm')
                  ? '模型调用可能产生费用。'
                  : '使用已保存的工作流执行。'}
              </p>
              <RunFields
                definition={preparedRun.current}
                text={input}
                onChange={setInput}
              />
            </>
          )}
          <ErrorBanner message={error} />
          <div className="modal-actions">
            <button
              className="button secondary"
              disabled={busy}
              onClick={cancelRunInput}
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
