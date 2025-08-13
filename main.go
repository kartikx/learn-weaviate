package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"

	"github.com/weaviate/weaviate-go-client/v5/weaviate"
	"github.com/weaviate/weaviate-go-client/v5/weaviate/graphql"
	"github.com/weaviate/weaviate/entities/models"
)

func createCollection(client *weaviate.Client, collectionName string) error {
	// Check if collection already exists
	exists, err := client.Schema().ClassGetter().WithClassName(collectionName).Do(context.Background())
	if err == nil && exists != nil {
		return fmt.Errorf("collection '%s' already exists", collectionName)
	}

	fmt.Printf("Creating collection '%s'\n", collectionName)

	// Define the collection
	classObj := &models.Class{
		Class:      collectionName,
		Vectorizer: "text2vec-ollama",
		ModuleConfig: map[string]interface{}{
			"text2vec-ollama": map[string]interface{}{ // Configure the Ollama embedding integration
				"apiEndpoint": "http://host.docker.internal:11434", // Allow Weaviate from within a Docker container to contact your Ollama instance
				"model":       "nomic-embed-text",                  // The model to use
			},
			"generative-ollama": map[string]interface{}{ // Configure the Ollama generative integration
				"apiEndpoint": "http://host.docker.internal:11434", // Allow Weaviate from within a Docker container to contact your Ollama instance
				"model":       "llama3.2",                          // The model to use
			},
		},
	}

	// add the collection
	err = client.Schema().ClassCreator().WithClass(classObj).Do(context.Background())

	return err
}

func loadReadme(client *weaviate.Client, collectionName string) error {
	// Define the GitHub URLs for README files
	github_urls := []string{
		"https://raw.githubusercontent.com/openai/openai-go/refs/heads/main/README.md",
		"https://raw.githubusercontent.com/vllm-project/vllm/main/README.md",
		"https://raw.githubusercontent.com/sgl-project/sglang/main/README.md",
		"https://raw.githubusercontent.com/anthropics/anthropic-sdk-typescript/main/README.md",
	}

	fmt.Println("Reading README files from GitHub repositories...")
	fmt.Println("================================================")

	// Create a slice to store objects for batch writing
	objects := make([]*models.Object, 0, len(github_urls))

	// Read and print content from each README
	for i, url := range github_urls {
		fmt.Printf("\n--- README %d: %s ---\n", i+1, url)
		fmt.Println(strings.Repeat("=", 50))

		// Fetch the README content
		resp, err := http.Get(url)
		if err != nil {
			fmt.Printf("Error fetching %s: %v\n", url, err)
			continue
		}
		defer resp.Body.Close()

		// Check if the request was successful
		if resp.StatusCode != http.StatusOK {
			fmt.Printf("Error: HTTP %d for %s\n", resp.StatusCode, url)
			continue
		}

		// Read the response body
		body, err := io.ReadAll(resp.Body)
		if err != nil {
			fmt.Printf("Error reading response body from %s: %v\n", url, err)
			continue
		}

		// Print just the first 50 characters of the README content
		content := string(body)
		if len(content) > 50 {
			fmt.Printf("Content (first 50 chars): %s...\n", content[:100])
		} else {
			fmt.Printf("Content: %s\n", content)
		}

		// Extract project name from URL
		// URL format: https://raw.githubusercontent.com/org/repo/refs/heads/main/README.md
		parts := strings.Split(url, "/")
		projectName := "unknown"
		if len(parts) >= 5 {
			projectName = parts[4] // Extract the repo name
		}

		// Create object for this README
		object := &models.Object{
			Class: collectionName,
			Properties: map[string]any{
				"content":      content,
				"title": projectName,
				"url":          url,
			},
		}
		objects = append(objects, object)
	}

	// Batch write all objects to the database
	if len(objects) > 0 {
		fmt.Printf("\nWriting %d README objects to database...\n", len(objects))
		batchRes, err := client.Batch().ObjectsBatcher().WithObjects(objects...).Do(context.Background())
		if err != nil {
			return fmt.Errorf("error in batch write: %v", err)
		}

		// Check for any errors in the batch response
		for _, res := range batchRes {
			if res.Result.Errors != nil {
				return fmt.Errorf("error in batch write: %v", res.Result.Errors)
			}
		}

		fmt.Printf("Successfully wrote %d README objects to database\n", len(objects))
	} else {
		fmt.Println("No objects to write to database")
	}

	return nil
}

func loadData(client *weaviate.Client, collectionName string) error {
	fmt.Printf("Loading data into collection '%s'\n", collectionName)

    // Retrieve the data
    data, err := http.DefaultClient.Get("https://raw.githubusercontent.com/weaviate-tutorials/quickstart/main/data/jeopardy_tiny.json")
    if err != nil {
        return err
    }
    defer data.Body.Close()

    // Decode the data
    var items []map[string]string
    if err := json.NewDecoder(data.Body).Decode(&items); err != nil {
        return err
    }

    // convert items into a slice of models.Object
    objects := make([]*models.Object, len(items))
    for i := range items {
        objects[i] = &models.Object{
            Class: collectionName,
            Properties: map[string]any{
                "category": items[i]["Category"],
                "question": items[i]["Question"],
                "answer":   items[i]["Answer"],
            },
        }
    }

    // batch write items
    batchRes, err := client.Batch().ObjectsBatcher().WithObjects(objects...).Do(context.Background())
    if err != nil {
        return err
    }
    for _, res := range batchRes {
        if res.Result.Errors != nil {
			return fmt.Errorf("error: %v", res.Result.Errors)
		}
	}

	return nil
}

func queryData(client *weaviate.Client, collectionName string, query string) (*models.GraphQLResponse, error) {
    ctx := context.Background()

	query_string := (&graphql.BM25ArgumentBuilder{}).WithQuery(query)

    response, err := client.GraphQL().Get().
        WithClassName(collectionName).
		WithFields(
            graphql.Field{Name: "title"},
            graphql.Field{Name: "content"},
        ).
		WithBM25(query_string).
		// WithNearText(client.GraphQL().NearTextArgBuilder().
        //     WithConcepts([]string{query})).
		// WithHybrid(client.GraphQL().HybridArgumentBuilder().WithQuery(query)).
		WithLimit(1).
        Do(ctx)

	if err != nil {
		return nil, err
	}

	return response, nil
}

func main() {
	cfg := weaviate.Config{
		Host:   "localhost:8080",
		Scheme: "http",
	}

	client, err := weaviate.NewClient(cfg)
	if err != nil {
		fmt.Println(err)
	}

	// err = createCollection(client, "Readme")
	// if err != nil {
	// 	fmt.Println(err)
	// }

	// err = loadReadme(client, "Readme")
	// if err != nil {
	// 	fmt.Println(err)
	// }

	for true {
		fmt.Printf("> ")
		scanner := bufio.NewScanner(os.Stdin)
		scanner.Scan()
		input := scanner.Text()
		response, err := queryData(client, "Readme", input)
		if err != nil {
			fmt.Println(err)
		}
		content := response.Data["Get"]
		fmt.Printf("%s\n",content)
	}
}
