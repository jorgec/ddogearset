/// <reference types="svelte" />
/// <reference types="vite/client" />

declare namespace svelte {
    namespace JSX {
        interface HTMLAttributes<T extends EventTarget> {
            onconsider?: (e: CustomEvent<any>) => void;
            onfinalize?: (e: CustomEvent<any>) => void;
        }
    }
}
