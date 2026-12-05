import React from 'react'
import ReactDOM from 'react-dom/client'
import App from './App'
import './theme.css'
import { listenForClose } from './closeGuard'

class ErrorBoundary extends React.Component<{ children: React.ReactNode }, { error: Error | null }> {
  state: { error: Error | null } = { error: null }
  static getDerivedStateFromError(error: Error) {
    return { error }
  }
  render() {
    if (this.state.error) {
      return (
        <div style={{ padding: 28, color: '#e6edf3', fontFamily: 'system-ui, sans-serif' }}>
          <h2 style={{ margin: '0 0 8px', fontSize: 16 }}>界面渲染异常</h2>
          <pre style={{ whiteSpace: 'pre-wrap', color: '#f85149', fontSize: 12, margin: '0 0 14px' }}>
            {this.state.error.message || String(this.state.error)}
          </pre>
          <button className="btn primary" onClick={() => window.location.reload()}>重新加载界面</button>
        </div>
      )
    }
    return this.props.children
  }
}

listenForClose()

ReactDOM.createRoot(document.getElementById('root') as HTMLElement).render(
  <React.StrictMode>
    <ErrorBoundary>
      <App />
    </ErrorBoundary>
  </React.StrictMode>,
)
