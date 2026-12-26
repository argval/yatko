"use client";

import { Component, type ReactNode } from "react";
import { notFound } from "next/navigation";

function AnswerNotFound(): never {
  notFound();
}

/**
 * Answers HTTP 404 + noindex and still shows a card that knows owner and repo,
 * which not-found.tsx cannot receive. notFound() sets the status during the
 * server render; in the browser this boundary swaps in the card.
 */
export class NotFoundStatus extends Component<{ card: ReactNode }, { caught: boolean }> {
  state = { caught: false };

  static getDerivedStateFromError() {
    return { caught: true };
  }

  render() {
    if (!this.state.caught) return <AnswerNotFound />;
    return (
      <>
        <meta name="robots" content="noindex" />
        {this.props.card}
      </>
    );
  }
}
