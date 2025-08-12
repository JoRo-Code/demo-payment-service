package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
)

// Service URLs - would come from environment variables in real app
var (
	USER_SERVICE_URL        = getEnv("USER_SERVICE_URL", "http://user-service:3001")
	TRANSACTION_SERVICE_URL = getEnv("TRANSACTION_SERVICE_URL", "http://transaction-service:3003")
)

// Data structures
type PaymentMethod struct {
	ID          string    `json:"id"`
	UserID      string    `json:"userId"`
	Type        string    `json:"type"` // "bank_account", "card"
	BankName    string    `json:"bankName"`
	AccountLast4 string   `json:"accountLast4"`
	IsDefault   bool      `json:"isDefault"`
	IsVerified  bool      `json:"isVerified"`
	CreatedAt   time.Time `json:"createdAt"`
}

type UserBalance struct {
	UserID    string  `json:"userId"`
	Balance   float64 `json:"balance"`
	Currency  string  `json:"currency"`
	UpdatedAt time.Time `json:"updatedAt"`
}

type BankAccount struct {
	BankName      string `json:"bankName"`
	AccountNumber string `json:"accountNumber"`
	ClearingCode  string `json:"clearingCode"`
}

type AuthorizeRequest struct {
	UserID          string  `json:"userId"`
	Amount          float64 `json:"amount"`
	Currency        string  `json:"currency"`
	PaymentMethodID string  `json:"paymentMethodId"`
	Description     string  `json:"description"`
}

type AuthorizeResponse struct {
	AuthorizationID string `json:"authorizationId"`
	Status          string `json:"status"`
	ExpiresAt       time.Time `json:"expiresAt"`
}

// Mock data storage
var mockPaymentMethods = []PaymentMethod{
	{
		ID:          "pm_swedbank_123",
		UserID:      "usr_123456789",
		Type:        "bank_account",
		BankName:    "Swedbank",
		AccountLast4: "1234",
		IsDefault:   true,
		IsVerified:  true,
		CreatedAt:   time.Now().AddDate(0, -2, 0),
	},
	{
		ID:          "pm_handelsbanken_456",
		UserID:      "usr_987654321",
		Type:        "bank_account",
		BankName:    "Handelsbanken",
		AccountLast4: "5678",
		IsDefault:   true,
		IsVerified:  true,
		CreatedAt:   time.Now().AddDate(0, -1, 0),
	},
}

var mockBalances = []UserBalance{
	{
		UserID:    "usr_123456789",
		Balance:   1250.50,
		Currency:  "SEK",
		UpdatedAt: time.Now(),
	},
	{
		UserID:    "usr_987654321",
		Balance:   3000.00,
		Currency:  "SEK",
		UpdatedAt: time.Now(),
	},
}

// GET /users/:id/payment-methods - Get user's payment methods
func getUserPaymentMethods(c *gin.Context) {
	userID := c.Param("id")

	// Validate user exists by calling user service
	if !validateUserExists(userID) {
		c.JSON(http.StatusNotFound, gin.H{"error": "User not found"})
		return
	}

	// Filter payment methods for this user
	var userPaymentMethods []PaymentMethod
	for _, pm := range mockPaymentMethods {
		if pm.UserID == userID {
			userPaymentMethods = append(userPaymentMethods, pm)
		}
	}

	c.JSON(http.StatusOK, gin.H{
		"paymentMethods": userPaymentMethods,
		"count":         len(userPaymentMethods),
	})
}

// POST /users/:id/payment-methods - Add new payment method
func addPaymentMethod(c *gin.Context) {
	userID := c.Param("id")

	var bankAccount BankAccount
	if err := c.ShouldBindJSON(&bankAccount); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request body"})
		return
	}

	// Validate Swedish bank account format
	if !validateSwedishBankAccount(bankAccount.ClearingCode, bankAccount.AccountNumber) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid Swedish bank account format"})
		return
	}

	// Validate user exists by calling user service
	if !validateUserExists(userID) {
		c.JSON(http.StatusNotFound, gin.H{"error": "User not found"})
		return
	}

	// Mock bank verification (in real app would call actual bank API)
	if !verifyBankAccount(bankAccount) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Bank account verification failed"})
		return
	}

	// Create new payment method
	newPaymentMethod := PaymentMethod{
		ID:          generatePaymentMethodID(),
		UserID:      userID,
		Type:        "bank_account",
		BankName:    bankAccount.BankName,
		AccountLast4: bankAccount.AccountNumber[len(bankAccount.AccountNumber)-4:],
		IsDefault:   len(getUserPaymentMethodsByID(userID)) == 0, // First payment method is default
		IsVerified:  true,
		CreatedAt:   time.Now(),
	}

	mockPaymentMethods = append(mockPaymentMethods, newPaymentMethod)

	// Notify user service about new payment method
	notifyUserServicePaymentMethodAdded(userID, newPaymentMethod.ID)

	c.JSON(http.StatusCreated, gin.H{
		"message":       "Payment method added successfully",
		"paymentMethod": newPaymentMethod,
	})
}

// GET /users/:id/balance - Get user's current balance
func getUserBalance(c *gin.Context) {
	userID := c.Param("id")

	// Find user's balance
	for _, balance := range mockBalances {
		if balance.UserID == userID {
			c.JSON(http.StatusOK, gin.H{
				"balance":  balance.Balance,
				"currency": balance.Currency,
				"updatedAt": balance.UpdatedAt,
			})
			return
		}
	}

	// If no balance found, create default balance
	newBalance := UserBalance{
		UserID:    userID,
		Balance:   0.0,
		Currency:  "SEK",
		UpdatedAt: time.Now(),
	}
	mockBalances = append(mockBalances, newBalance)

	c.JSON(http.StatusOK, gin.H{
		"balance":  newBalance.Balance,
		"currency": newBalance.Currency,
		"updatedAt": newBalance.UpdatedAt,
	})
}

// POST /payments/authorize - Authorize a payment
func authorizePayment(c *gin.Context) {
	var request AuthorizeRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request body"})
		return
	}

	// Validate user exists by calling user service
	userValidation := validateUserWithDetails(request.UserID)
	if !userValidation.Valid {
		c.JSON(http.StatusNotFound, gin.H{"error": "User not found"})
		return
	}

	// Check if user has sufficient balance
	userBalance := getUserBalanceByID(request.UserID)
	if userBalance == nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "User balance not found"})
		return
	}

	if userBalance.Balance < request.Amount {
		c.JSON(http.StatusBadRequest, gin.H{
			"error": "Insufficient funds",
			"available": userBalance.Balance,
			"requested": request.Amount,
		})
		return
	}

	// Validate payment method belongs to user
	paymentMethod := getPaymentMethodByID(request.PaymentMethodID)
	if paymentMethod == nil || paymentMethod.UserID != request.UserID {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid payment method"})
		return
	}

	// Create authorization
	authorization := AuthorizeResponse{
		AuthorizationID: generateAuthorizationID(),
		Status:         "authorized",
		ExpiresAt:      time.Now().Add(15 * time.Minute), // 15 minutes to complete
	}

	// Reserve funds (mock implementation)
	reserveFunds(request.UserID, request.Amount)

	// Notify transaction service about authorization
	notifyTransactionServiceAuthorized(authorization.AuthorizationID, request)

	c.JSON(http.StatusOK, authorization)
}

// POST /payments/capture/:authId - Capture an authorized payment
func capturePayment(c *gin.Context) {
	authID := c.Param("authId")

	// In real app, would look up authorization in database
	// For demo, just validate format
	if !strings.HasPrefix(authID, "auth_") {
		c.JSON(http.StatusNotFound, gin.H{"error": "Authorization not found"})
		return
	}

	var captureRequest struct {
		Amount float64 `json:"amount"`
	}

	if err := c.ShouldBindJSON(&captureRequest); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request body"})
		return
	}

	// Mock capture logic
	captureID := generateCaptureID()

	// Notify transaction service about capture
	notifyTransactionServiceCaptured(authID, captureID, captureRequest.Amount)

	c.JSON(http.StatusOK, gin.H{
		"captureId": captureID,
		"status":   "captured",
		"amount":   captureRequest.Amount,
		"capturedAt": time.Now(),
	})
}

// POST /users/created - Handle new user creation (called by user service)
func handleUserCreated(c *gin.Context) {
	var userInfo struct {
		UserID      string `json:"userId"`
		PhoneNumber string `json:"phoneNumber"`
		Email       string `json:"email"`
	}

	if err := c.ShouldBindJSON(&userInfo); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request body"})
		return
	}

	// Initialize user balance
	newBalance := UserBalance{
		UserID:    userInfo.UserID,
		Balance:   0.0,
		Currency:  "SEK",
		UpdatedAt: time.Now(),
	}

	mockBalances = append(mockBalances, newBalance)

	log.Printf("Created balance for new user: %s", userInfo.UserID)

	c.JSON(http.StatusCreated, gin.H{
		"message": "User payment profile created",
		"userId":  userInfo.UserID,
	})
}

// POST /users/:id/verified - Handle user verification (called by user service)
func handleUserVerified(c *gin.Context) {
	userID := c.Param("id")

	var verificationInfo struct {
		PhoneNumber string `json:"phoneNumber"`
	}

	if err := c.ShouldBindJSON(&verificationInfo); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request body"})
		return
	}

	// Update user's payment methods to verified status
	for i := range mockPaymentMethods {
		if mockPaymentMethods[i].UserID == userID {
			mockPaymentMethods[i].IsVerified = true
		}
	}

	log.Printf("Verified payment methods for user: %s", userID)

	c.JSON(http.StatusOK, gin.H{
		"message": "User payment methods verified",
		"userId":  userID,
	})
}

// GET /payments/:id/status - Get payment status
func getPaymentStatus(c *gin.Context) {
	paymentID := c.Param("id")

	// Call transaction service to get payment details
	transactionDetails := getTransactionDetails(paymentID)
	if transactionDetails == nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Payment not found"})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"paymentId": paymentID,
		"status":   "completed",
		"details":  transactionDetails,
	})
}

// Helper functions

func validateUserExists(userID string) bool {
	// Call user service to validate user exists
	url := fmt.Sprintf("%s/users/validate", USER_SERVICE_URL)
	requestBody := map[string]string{"userId": userID}
	
	jsonData, _ := json.Marshal(requestBody)
	
	resp, err := http.Post(url, "application/json", bytes.NewBuffer(jsonData))
	if err != nil {
		log.Printf("Error calling user service: %v", err)
		return false
	}
	defer resp.Body.Close()

	var validation struct {
		Valid bool `json:"valid"`
	}
	
	json.NewDecoder(resp.Body).Decode(&validation)
	return validation.Valid
}

func validateUserWithDetails(userID string) struct {
	Valid bool `json:"valid"`
	User  map[string]interface{} `json:"user"`
} {
	// Call user service to validate user and get details
	url := fmt.Sprintf("%s/users/validate", USER_SERVICE_URL)
	requestBody := map[string]string{"userId": userID}
	
	jsonData, _ := json.Marshal(requestBody)
	
	resp, err := http.Post(url, "application/json", bytes.NewBuffer(jsonData))
	if err != nil {
		log.Printf("Error calling user service: %v", err)
		return struct {
			Valid bool `json:"valid"`
			User  map[string]interface{} `json:"user"`
		}{Valid: false}
	}
	defer resp.Body.Close()

	var validation struct {
		Valid bool `json:"valid"`
		User  map[string]interface{} `json:"user"`
	}
	
	json.NewDecoder(resp.Body).Decode(&validation)
	return validation
}

func validateSwedishBankAccount(clearingCode, accountNumber string) bool {
	// Swedish bank account validation
	// Clearing code: 4 digits, Account number: 7-10 digits
	if len(clearingCode) != 4 {
		return false
	}
	if len(accountNumber) < 7 || len(accountNumber) > 10 {
		return false
	}
	
	// Convert to integers to validate they're numeric
	if _, err := strconv.Atoi(clearingCode); err != nil {
		return false
	}
	if _, err := strconv.Atoi(accountNumber); err != nil {
		return false
	}
	
	return true
}

func verifyBankAccount(account BankAccount) bool {
	// Mock bank verification - in real app would call bank API
	supportedBanks := []string{"Swedbank", "Handelsbanken", "SEB", "Nordea", "Danske Bank"}
	
	for _, bank := range supportedBanks {
		if account.BankName == bank {
			return true
		}
	}
	return false
}

func notifyUserServicePaymentMethodAdded(userID, paymentMethodID string) {
	// Notify user service about new payment method
	url := fmt.Sprintf("%s/users/%s/payment-method-added", USER_SERVICE_URL, userID)
	requestBody := map[string]string{
		"paymentMethodId": paymentMethodID,
	}
	
	jsonData, _ := json.Marshal(requestBody)
	
	go func() {
		resp, err := http.Post(url, "application/json", bytes.NewBuffer(jsonData))
		if err != nil {
			log.Printf("Error notifying user service: %v", err)
			return
		}
		resp.Body.Close()
	}()
}

func notifyTransactionServiceAuthorized(authID string, request AuthorizeRequest) {
	// Notify transaction service about authorization
	url := fmt.Sprintf("%s/payments/authorized", TRANSACTION_SERVICE_URL)
	requestBody := map[string]interface{}{
		"authorizationId": authID,
		"userId":         request.UserID,
		"amount":         request.Amount,
		"currency":       request.Currency,
		"description":    request.Description,
	}
	
	jsonData, _ := json.Marshal(requestBody)
	
	go func() {
		resp, err := http.Post(url, "application/json", bytes.NewBuffer(jsonData))
		if err != nil {
			log.Printf("Error notifying transaction service: %v", err)
			return
		}
		resp.Body.Close()
	}()
}

func notifyTransactionServiceCaptured(authID, captureID string, amount float64) {
	// Notify transaction service about capture
	url := fmt.Sprintf("%s/payments/captured", TRANSACTION_SERVICE_URL)
	requestBody := map[string]interface{}{
		"authorizationId": authID,
		"captureId":      captureID,
		"amount":         amount,
		"capturedAt":     time.Now(),
	}
	
	jsonData, _ := json.Marshal(requestBody)
	
	go func() {
		resp, err := http.Post(url, "application/json", bytes.NewBuffer(jsonData))
		if err != nil {
			log.Printf("Error notifying transaction service: %v", err)
			return
		}
		resp.Body.Close()
	}()
}

func getTransactionDetails(paymentID string) map[string]interface{} {
	// Get transaction details from transaction service
	url := fmt.Sprintf("%s/transactions/%s", TRANSACTION_SERVICE_URL, paymentID)
	
	resp, err := http.Get(url)
	if err != nil {
		log.Printf("Error calling transaction service: %v", err)
		return nil
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil
	}

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil
	}

	var details map[string]interface{}
	json.Unmarshal(body, &details)
	return details
}

func getUserPaymentMethodsByID(userID string) []PaymentMethod {
	var methods []PaymentMethod
	for _, pm := range mockPaymentMethods {
		if pm.UserID == userID {
			methods = append(methods, pm)
		}
	}
	return methods
}

func getUserBalanceByID(userID string) *UserBalance {
	for i := range mockBalances {
		if mockBalances[i].UserID == userID {
			return &mockBalances[i]
		}
	}
	return nil
}

func getPaymentMethodByID(paymentMethodID string) *PaymentMethod {
	for i := range mockPaymentMethods {
		if mockPaymentMethods[i].ID == paymentMethodID {
			return &mockPaymentMethods[i]
		}
	}
	return nil
}

func reserveFunds(userID string, amount float64) {
	// Mock fund reservation
	balance := getUserBalanceByID(userID)
	if balance != nil {
		balance.Balance -= amount
		balance.UpdatedAt = time.Now()
	}
}

func generatePaymentMethodID() string {
	return fmt.Sprintf("pm_%d", time.Now().UnixNano())
}

func generateAuthorizationID() string {
	return fmt.Sprintf("auth_%d", time.Now().UnixNano())
}

func generateCaptureID() string {
	return fmt.Sprintf("cap_%d", time.Now().UnixNano())
}

func getEnv(key, defaultValue string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return defaultValue
}

// Routes setup function
func SetupRoutes() *gin.Engine {
	router := gin.Default()

	// Payment method routes
	router.GET("/users/:id/payment-methods", getUserPaymentMethods)
	router.POST("/users/:id/payment-methods", addPaymentMethod)
	router.GET("/users/:id/balance", getUserBalance)

	// Payment processing routes
	router.POST("/payments/authorize", authorizePayment)
	router.POST("/payments/capture/:authId", capturePayment)
	router.GET("/payments/:id/status", getPaymentStatus)

	// Service-to-service communication routes
	router.POST("/users/created", handleUserCreated)
	router.POST("/users/:id/verified", handleUserVerified)

	// Health check
	router.GET("/health", func(c *gin.Context) {
		c.JSON(200, gin.H{
			"status":    "ok",
			"service":   "payment-service-go",
			"port":      3002,
			"language":  "Go",
			"framework": "Gin",
		})
	})

	return router
}

func main() {
	log.Printf("Starting Payment Service (Go/Gin) on port 3002")
	
	router := SetupRoutes()
	
	if err := router.Run(":3002"); err != nil {
		log.Fatal("Failed to start server:", err)
	}
}
