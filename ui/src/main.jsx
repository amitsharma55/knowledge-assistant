import React from 'react';
import { createRoot } from 'react-dom/client';
import App from './App.jsx';
import './index.css';
import { initialTheme } from './theme.js';

// Before the first render, so the page never paints in the wrong theme.
document.documentElement.dataset.theme = initialTheme();

createRoot(document.getElementById('root')).render(<App />);
